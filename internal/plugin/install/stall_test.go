package install

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// lowerTimeouts sets the timeouts of every download for one test.
func lowerTimeouts(t *testing.T, header, idle time.Duration) {
	t.Helper()
	oldHeader, oldIdle := headerTimeout, idleTimeout
	headerTimeout, idleTimeout = header, idle
	t.Cleanup(func() { headerTimeout, idleTimeout = oldHeader, oldIdle })
}

// A server that sends no answer, sends its header and then no byte, or
// stops sending its body, fails the install once the timeout passes,
// rather than holding it until a CI job's own limit; one that sends its
// body slowly but steadily is waited for, since no bound covers a whole
// download. The test gives each install 10 s at most, so a break that waits
// forever fails it. The timeouts are a second, and the slow body's pause
// 20 ms, so a loaded machine running the race detector still keeps to
// them; the slow body takes longer than the idle timeout in all. Planted
// breaks: answer starting no header timer; watchBody's timer never firing;
// Read not resetting the timer.
func TestADownloadThatStallsTimesOut(t *testing.T) {
	lowerTimeouts(t, time.Second, time.Second)
	for _, stall := range []string{"header", "silent", "body"} {
		w := newWorld(t)
		w.publish("0.1.0", []string{this}, "")
		w.stall = stall
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		err := w.in.Install(ctx, Request{Plugins: []string{"csv@0.1.0"}})
		cancel()
		if err == nil || !strings.Contains(err.Error(), "the server sent nothing for 1s") || !strings.Contains(err.Error(), "checksums.txt") {
			t.Errorf("a server that stalls on the %s: %v", stall, err)
		}
		if w.lock() != "" {
			t.Error("a lock was written")
		}
	}
	w := newWorld(t)
	w.publish("0.1.0", []string{this}, "")
	w.stall, w.pause = "slow", 20*time.Millisecond
	start := time.Now()
	w.install(Request{Plugins: []string{"csv@0.1.0"}})
	if d := time.Since(start); d < idleTimeout {
		t.Errorf("the slow body took %s, no longer than the idle timeout, so it shows nothing", d)
	}
}

// The fake server's stall never answers: once the client sends its
// close_notify, as tls.Conn does when the Transport gives up, the server
// closes the connection, and the 200 with an empty body that net/http
// writes for a handler that returns never reaches the client. That answer
// made TestADownloadThatStallsTimesOut fail on a loaded node, with a
// checksums file that lists no build. Planted break: the stall returning
// once the client has gone.
func TestAStalledServerNeverAnswers(t *testing.T) {
	w := newWorld(t)
	w.publish("0.1.0", []string{this}, "")
	w.stall = "header"
	var path string
	for p := range w.assets {
		if strings.HasSuffix(p, "_checksums.txt") {
			path = p
		}
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(w.serve))
	defer srv.Close()
	d := tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true}}
	nc, err := d.DialContext(t.Context(), "tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn := nc.(*tls.Conn)
	defer conn.Close()
	if _, err := fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: github.com\r\n\r\n", path); err != nil {
		t.Fatal(err)
	}
	if err := conn.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(conn); path == "" || len(got) > 0 {
		t.Errorf("the stalled server for %q answered %q", path, got)
	}
}
