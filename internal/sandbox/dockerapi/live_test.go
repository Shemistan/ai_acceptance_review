//go:build sandbox

package dockerapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/sandbox"
)

// Both roles are trusted synthetic fixtures. The probe runs in the internal
// network, so no host port or external DNS lookup is needed.
const fixture = `package fixture

import (
 "errors"
 "fmt"
 "io"
 "net"
 "net/http"
 "os"
 "sync/atomic"
 "syscall"
 "testing"
 "time"
)

func TestServe(t *testing.T) {
 if os.Getuid()!=65534 { t.Fatal("unexpected uid") }
 if _,err:=os.Stat("/var/run/docker.sock"); !os.IsNotExist(err) { t.Fatal("socket exposed") }
 if err:=os.WriteFile("/forbidden", nil, 0600); err==nil { t.Fatal("writable root") }
 conn,err:=net.DialTimeout("tcp4","192.0.2.1:443",time.Second)
 if err==nil {conn.Close(); t.Fatal("external dial succeeded")}
 if !errors.Is(err,syscall.ENETUNREACH) && !errors.Is(err,syscall.EHOSTUNREACH) && !errors.Is(err,syscall.EACCES) { t.Fatal(err) }
 var hits atomic.Int32
 t.Fatal(http.ListenAndServe(":8080",http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  fmt.Fprintf(w,"isolated %d",hits.Add(1))
 })))
}

func TestProbe(t *testing.T) {
 client:=http.Client{Timeout:time.Second}
 for i:=0;i<40;i++{
  r,err:=client.Get("http://fixture:8080/")
  if err!=nil { time.Sleep(100*time.Millisecond); continue }
  b,err:=io.ReadAll(io.LimitReader(r.Body,128))
  r.Body.Close()
  if err!=nil || r.StatusCode!=200 {t.Fatal("HTTP probe failed")}
  t.Log(string(b))
  return
 }
 t.Fatal("unreachable fixture")
}
`

func TestT24_T51_LiveScratch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	c, err := New(ctx, "")
	if errors.Is(err, ErrUnavailable) {
		t.Skipf("%v; retry: go test -count=1 -v -tags sandbox ./internal/sandbox/...", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, body := range map[string]string{"go.mod": "module example.test/fixture\n\ngo 1.24\n", "fixture_test.go": fixture} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	b, err := (gobuild.Builder{}).Build(ctx, gobuild.Request{Snapshot: dir, Package: ".", Arch: c.Arch, Test: true})
	if err != nil {
		t.Fatal(err)
	}
	l := sandbox.Labels{RunID: rand.Text(), JobID: "live", Created: time.Now()}
	defer func() {
		if err := sandbox.Cleanup(c, l); err != nil {
			t.Error(err)
		}
	}()
	image, err := c.BuildImageFromScratch(ctx, b.Data, l)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := c.ImagePresent(ctx, image); err != nil || !ok {
		t.Fatalf("image missing: %v", err)
	}
	network, err := c.CreateNetwork(ctx, l)
	if err != nil {
		t.Fatal(err)
	}
	s := sandbox.HardenedSpec(image, l)
	s.NetworkMode, s.NetworkID, s.NetworkAlias = "internal", network, "fixture"
	s.Args = append(gobuild.TestArgs(), "-test.run=^TestServe$")
	server, err := c.Run(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	s.NetworkAlias = ""
	s.Args = append(gobuild.TestArgs(), "-test.run=^TestProbe$")
	s.Timeout = 15 * time.Second
	for i := 1; i <= 2; i++ {
		probe, err := c.Run(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		exit, err := probe.Wait(ctx)
		if err != nil {
			t.Fatal(err)
		}
		stdout, stderr, err := probe.Logs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		r, err := gobuild.ParseTestOutput("example.test/fixture", stdout)
		if err != nil || exit != 0 || r.Executed() != 1 || r.Tests[0].Status != "pass" || !bytes.Contains(stdout, []byte(fmt.Sprintf("isolated %d", i))) {
			logs, _, _ := server.Logs(ctx)
			t.Fatalf("probe %d: %v exit %d %q %q server %q", i, err, exit, stdout, stderr, logs)
		}
	}
	wait, done := context.WithTimeout(ctx, 200*time.Millisecond)
	defer done()
	if _, err := server.Wait(wait); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected timeout, got %v", err)
	}
	for _, kind := range []string{"containers", "networks", "images"} {
		items, err := c.list(ctx, kind, l)
		if err != nil || len(items) != 0 {
			t.Errorf("remaining %s: %v %v", kind, items, err)
		}
	}
	if ok, err := c.ImagePresent(ctx, image); err != nil || ok {
		t.Errorf("image still present: %v", err)
	}
}
