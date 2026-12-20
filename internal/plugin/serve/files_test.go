package serve

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// values are n values of file, each on its own line.
func values(file string, n int) []wire.Value {
	out := make([]wire.Value, n)
	for i := range out {
		out[i] = wire.Value{File: file, Line: i + 1}
	}
	return out
}

// EachFile reads the files in their order, each with what the files before
// it left of wire.MaxValues, and returns their values in that order.
// Planted breaks: every file read with the whole of wire.MaxValues; the
// values of each file put before those of the files read earlier.
func TestEachFileReadsInOrderWithTheRoomLeft(t *testing.T) {
	files := []wire.File{{Path: "a"}, {Path: "b"}, {Path: "c"}}
	counts := map[string]int{"a": 3, "b": wire.MaxValues - 5, "c": 2}
	var rooms []string
	got, err := EachFile(files, func(f wire.File, room int) ([]wire.Value, error) {
		rooms = append(rooms, f.Path+":"+strconv.Itoa(room))
		return values(f.Path, counts[f.Path]), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "a:100000 b:99997 c:2"; strings.Join(rooms, " ") != want {
		t.Errorf("read with rooms %s, want %s", strings.Join(rooms, " "), want)
	}
	if len(got) != wire.MaxValues || got[0].File != "a" || got[3].File != "b" || got[wire.MaxValues-1] != (wire.Value{File: "c", Line: 2}) {
		t.Errorf("got %d values, first %v, fourth %v, last %v", len(got), got[0], got[3], got[len(got)-1])
	}
}

// The first read that fails stops EachFile with its error, and no file
// after it is read. Planted breaks: the error dropped and the next file
// read; the values read before it returned beside the error.
func TestEachFileStopsAtTheFirstError(t *testing.T) {
	var read []string
	got, err := EachFile([]wire.File{{Path: "a"}, {Path: "b"}, {Path: "c"}}, func(f wire.File, _ int) ([]wire.Value, error) {
		read = append(read, f.Path)
		if f.Path == "b" {
			return nil, errors.New("b:1: refused")
		}
		return values(f.Path, 1), nil
	})
	if err == nil || err.Error() != "b:1: refused" || got != nil || strings.Join(read, " ") != "a b" {
		t.Errorf("got %v, %v after reading %v", got, err, read)
	}
}

// A read that returns more values than its room is refused, naming its
// file and the limit, so no reply holds more than wire.MaxValues however a
// plugin's read counts; one that fills its room exactly is not. Planted
// breaks: the check dropped; the check refusing a read that fills its room.
func TestEachFileRefusesAReadPastItsRoom(t *testing.T) {
	_, err := EachFile([]wire.File{{Path: "a"}, {Path: "b"}}, func(f wire.File, room int) ([]wire.Value, error) {
		if f.Path == "a" {
			return values("a", wire.MaxValues-1), nil
		}
		return values("b", room+1), nil
	})
	if want := "b: the files hold more than 100000 values, the limit"; err == nil || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}
	got, err := EachFile([]wire.File{{Path: "a"}}, func(_ wire.File, room int) ([]wire.Value, error) { return values("a", room), nil })
	if err != nil || len(got) != wire.MaxValues {
		t.Errorf("a read that fills its room: got %d values, %v", len(got), err)
	}
}

// With no file EachFile reads nothing and finds no value. Planted break:
// the loop reading once before it looks at the files.
func TestEachFileOfNoFileReadsNothing(t *testing.T) {
	got, err := EachFile(nil, func(wire.File, int) ([]wire.Value, error) { t.Fatal("read with no file"); return nil, nil })
	if err != nil || len(got) != 0 {
		t.Errorf("got %#v, %v", got, err)
	}
}

// Failed and NoValue are the replies errata reads as an error and as no
// value, with their message. Planted breaks: Failed writing values; NoValue
// writing error.
func TestTheRepliesOfAFailureAndOfNoValue(t *testing.T) {
	for _, c := range []struct {
		r    wire.ExtractReply
		want string
	}{
		{Failed(errors.New("f:1: bad")), `{"error":"f:1: bad"}`},
		{NoValue("nothing in f"), `{"no_value":"nothing in f"}`},
	} {
		got, err := json.Marshal(c.r)
		if err != nil || string(got) != c.want {
			t.Errorf("got %s, %v; want %s", got, err, c.want)
		}
	}
}

// Within returns what the read returns when it ends first, its error
// included. Planted break: Within returning the zero value on a read that
// ends first.
func TestWithinReturnsTheRead(t *testing.T) {
	never := make(chan time.Time)
	got, err := Within(never, func() (int, error) { return 7, errors.New("x") }, func() error { return errors.New("late") })
	if got != 7 || err == nil || err.Error() != "x" {
		t.Errorf("got %d, %v", got, err)
	}
}

// Within returns late's error at its deadline while the read goes on, and
// the read's goroutine ends once the read returns, though nothing waits for
// it, so a refused read never keeps a plugin running. The read here blocks
// until the test lets it go; the minute is how long the test waits for a
// step that takes microseconds. Planted breaks: the result channel
// unbuffered, so the goroutine waits forever to hand its result over;
// Within waiting on the read alone.
func TestAReadPastTheDeadlineEndsWithoutAWaiter(t *testing.T) {
	expired := make(chan time.Time)
	close(expired)
	release := make(chan struct{})
	got := make(chan error, 1)
	go func() {
		_, err := Within(expired, func() (int, error) { <-release; return 1, nil }, func() error { return errors.New("late") })
		got <- err
	}()
	select {
	case err := <-got:
		if err == nil || err.Error() != "late" {
			t.Fatalf("Within returned %v", err)
		}
	case <-time.After(time.Minute):
		close(release)
		t.Fatal("Within still waits on the read a minute past its deadline")
	}
	close(release)
	waitForReads(t, 0)
}

// waitForReads waits until Reads is want, and fails the test when a minute
// passes first, which is far past the microseconds the step takes.
func waitForReads(t *testing.T, want int) {
	t.Helper()
	for end := time.Now().Add(time.Minute); Reads() != want; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("Reads is %d a minute on, want %d", Reads(), want)
		}
	}
}

// Reads counts a read from its start to its end, so a plugin's test that
// waits for none to run waits on something real. Planted breaks: the count
// never raised; the count never lowered.
func TestReadsCountsAReadUntilItEnds(t *testing.T) {
	waitForReads(t, 0)
	release, started := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = Within(make(chan time.Time), func() (int, error) { close(started); <-release; return 0, nil }, func() error { return nil })
	}()
	<-started
	if got := Reads(); got != 1 {
		close(release)
		t.Fatalf("Reads is %d while one read runs", got)
	}
	close(release)
	<-done
	waitForReads(t, 0)
}

// Reply is an error reply for a read that failed, why there is no value
// for files that hold none, and the values otherwise: a request with no
// files is answered with an empty list of values, not with no value.
// Planted breaks: no value for a request with no files (len(files) >= 0);
// the values of a failed read.
func TestReplyAnswersAReadOfTheFiles(t *testing.T) {
	f := []wire.File{{Path: "f"}}
	nothing := func() string { return "nothing in f" }
	for _, c := range []struct {
		values []wire.Value
		err    error
		files  []wire.File
		want   string
	}{
		{[]wire.Value{}, nil, []wire.File{}, `{"values":[]}`},
		{[]wire.Value{}, nil, f, `{"no_value":"nothing in f"}`},
		{values("f", 1), nil, f, `{"values":[{"file":"f","line":1}]}`},
		{values("f", 1), errors.New("f:1: bad"), f, `{"error":"f:1: bad"}`},
	} {
		got, err := json.Marshal(Reply(c.values, c.err, c.files, nothing))
		if err != nil || string(got) != c.want {
			t.Errorf("got %s, %v; want %s", got, err, c.want)
		}
	}
}

// Late names the files and the deadline, and why a plugin keeps one, in
// the words the plugins' deadline tests pin. Planted break: the deadline
// left out of the message.
func TestLateNamesTheFilesAndTheDeadline(t *testing.T) {
	const want = "f.yaml: not read within 20s, the plugin's own deadline, which it keeps below errata's 30 s so it can still answer; parsing takes longer on a slower or busier machine, so a file near this deadline can pass it on one machine and not on another"
	if got := Late("f.yaml", 20*time.Second).Error(); got != want {
		t.Errorf("got %q", got)
	}
}

// A message names the one file of a request by its path, and more or none
// by how many. Planted break: FilesText naming the first of many.
func TestFilesTextNamesTheFiles(t *testing.T) {
	for want, files := range map[string][]wire.File{
		"a.yaml":      {{Path: "a.yaml"}},
		"the 2 files": {{Path: "a.yaml"}, {Path: "b.yaml"}},
		"the 0 files": nil,
	} {
		if got := FilesText(files); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
