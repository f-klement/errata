package install

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// stallRaw is the file every stalling server is asked for.
const stallRaw = "https://github.com/f-klement/errata-ext-csv/releases/download/v0.1.0/errata-ext-csv_0.1.0_checksums.txt"

// A server that sends no answer within headerTimeout, sends its header and
// then nothing of its body, or stops sending its body has the download
// cancelled with the stall, exactly the timeout after it last sent
// anything, rather than holding the install until a CI job's own limit.
// One that sends its body slowly, each byte just inside idleTimeout, is
// read whole however long it takes, since no bound covers a whole
// download. The test runs in a synctest bubble, where the timers count
// fake time that moves only while every goroutine of the test waits, so
// no load on the machine changes what it sees. Planted breaks: answer
// starting no header timer; watchBody's timer never firing; Read not
// resetting the timer.
func TestADownloadThatStallsTimesOut(t *testing.T) {
	for _, c := range []struct {
		stall  string
		server stallingServer
		wait   time.Duration
	}{
		{"sends no header", stallingServer{}, headerTimeout},
		{"sends no body", stallingServer{header: true}, idleTimeout},
		{"stops after a byte", stallingServer{header: true, sent: 1}, idleTimeout},
	} {
		synctest.Test(t, func(t *testing.T) {
			_, took, err := c.server.fetch(t)
			want := "GET " + stallRaw + ": the server sent nothing for " + c.wait.String()
			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("a server that %s: %v, want %q", c.stall, err, want)
			}
			if took != c.wait {
				t.Errorf("a server that %s was given up after %s, want %s", c.stall, took, c.wait)
			}
		})
	}
	synctest.Test(t, func(t *testing.T) {
		slow := stallingServer{header: true, sent: 5, pause: idleTimeout - time.Millisecond, done: true}
		got, took, err := slow.fetch(t)
		if err != nil || len(got) != slow.sent {
			t.Errorf("a server that sends its body slowly but steadily: %d bytes of %d, %v", len(got), slow.sent, err)
		}
		if took <= idleTimeout {
			t.Errorf("the slow body took %s, no longer than the idle timeout, so it shows nothing", took)
		}
	})
}

// stallingServer answers a GET with its header, when header is set, and
// then sent bytes of the body, each after pause. It ends the body when
// done is set, and otherwise sends nothing more. As net/http's transport
// does, it ends the answer with the request's error once the request is
// cancelled.
type stallingServer struct {
	header bool
	sent   int
	pause  time.Duration
	done   bool
}

func (s stallingServer) RoundTrip(r *http.Request) (*http.Response, error) {
	if !s.header {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	pr, pw := io.Pipe()
	context.AfterFunc(r.Context(), func() { pr.CloseWithError(r.Context().Err()) })
	go s.send(pw)
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{}, Body: pr, ContentLength: -1, Request: r}, nil
}

// send writes s's body to pw.
func (s stallingServer) send(pw *io.PipeWriter) {
	for range s.sent {
		time.Sleep(s.pause)
		if _, err := pw.Write([]byte{'1'}); err != nil {
			return
		}
	}
	if s.done {
		_ = pw.Close()
	}
}

// fetch downloads stallRaw from s through Installer.get, and gives what it
// read, the time that took and the download's error.
func (s stallingServer) fetch(t *testing.T) ([]byte, time.Duration, error) {
	t.Helper()
	in := &Installer{Client: &http.Client{Transport: s}}
	start := time.Now()
	body, err := in.get(t.Context(), stallRaw, false)
	if err != nil {
		return nil, time.Since(start), err
	}
	defer func() { _ = body.Close() }()
	got, err := io.ReadAll(body)
	return got, time.Since(start), err
}
