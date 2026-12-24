package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/server"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// sleeperRecord starts an unrelated process and returns its true identity.
func sleeperRecord(t *testing.T, port int) pidInfo {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	stat, err := runtime.ReadProcessStat(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := runtime.BootID()
	if err != nil {
		t.Fatal(err)
	}
	return pidInfo{PID: cmd.Process.Pid, Port: port, BootID: boot, StartTicks: stat.StartTicks}
}

func stillRunning(t *testing.T, pid int) {
	t.Helper()
	if stat, err := runtime.ReadProcessStat(pid); err != nil || stat.Exited {
		t.Fatalf("process %d was signaled: %+v %v", pid, stat, err)
	}
}

// A record left by a stopped distribution can name any process afterwards.
// Stop, routing and admission agree on which records prove an exit and which
// prove nothing, and none of them touches the process (TS-01.R55, INV §9).
func TestRecordedPIDNeverAuthorizesAnUnrelatedProcess(t *testing.T) {
	for name, tc := range map[string]struct {
		alter func(*pidInfo)
		stale bool
	}{
		"reused in the same boot": {func(i *pidInfo) { i.StartTicks-- }, true},
		"from an earlier boot":    {func(i *pidInfo) { i.BootID = "0ba827db-d983-4ea2-b9d6-d535a6a2cd3c" }, true},
		"truncated boot ID":       {func(i *pidInfo) { i.BootID = i.BootID[:10] }, false},
		"overflowing PID":         {func(i *pidInfo) { i.PID += 1 << 32 }, false},
		"legacy":                  {func(i *pidInfo) { i.BootID, i.StartTicks = "", 0 }, false},
		"partly written identity": {func(i *pidInfo) { i.StartTicks = 0 }, false},
		"impossible port":         {func(i *pidInfo) { i.Port = 70000 }, false},
		"running without a claim": {func(*pidInfo) {}, false},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			info := sleeperRecord(t, 4317)
			pid := info.PID
			tc.alter(&info)
			if err := writePidfile(home, info); err != nil {
				t.Fatal(err)
			}
			claim, claimErr := claimDashboard(home)
			if claimErr == nil {
				claim.release()
			}
			if (claimErr == nil) != tc.stale {
				t.Errorf("claim: %v", claimErr)
			}
			if _, kept, _ := readPidfile(home); kept == tc.stale {
				t.Errorf("record kept = %v", kept)
			}
			_ = writePidfile(home, info)
			if err := stopDashboard(home, time.Second); (err == nil) != tc.stale {
				t.Errorf("stop: %v", err)
			} else if err != nil && !strings.Contains(err.Error(), pidfilePath(home)) {
				t.Errorf("no recovery guidance: %v", err)
			}
			stillRunning(t, pid)
		})
	}

	// A dead legacy PID is independent proof of exit.
	home := t.TempDir()
	if err := writePidfile(home, pidInfo{PID: 2_000_000_000, Port: 4317}); err != nil {
		t.Fatal(err)
	}
	if err := stopDashboard(home, time.Second); err != nil {
		t.Fatal(err)
	}
	// Damage is never treated as absence, and setting the record aside recovers.
	if err := os.WriteFile(pidfilePath(home), []byte(`{"pid":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := claimDashboard(home); err == nil {
		t.Fatal("claimed over a damaged record")
	}
	if err := stopDashboard(home, time.Second); err == nil {
		t.Fatal("stop treated a damaged record as no dashboard")
	}
	if err := os.Rename(pidfilePath(home), pidfilePath(home)+".old"); err != nil {
		t.Fatal(err)
	}
	claim, err := claimDashboard(home)
	if err != nil {
		t.Fatal(err)
	}
	claim.release()
}

// Stop holds one process. When it will not exit, a record that changed
// meanwhile cancels the escalation; an unchanged one allows it.
func TestStopCancelsWhenTheRecordIsReplaced(t *testing.T) {
	if home := os.Getenv("CHUCK_TEST_STUB_OWNER"); home != "" {
		signal.Ignore(syscall.SIGTERM)
		claim := recordThisProcess(t, home, 4317)
		fmt.Println("ready")
		time.Sleep(time.Minute)
		goruntime.KeepAlive(claim)
		return
	}
	start := func(home string) (pidInfo, *exec.Cmd) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestStopCancelsWhenTheRecordIsReplaced$")
		cmd.Env = append(os.Environ(), "CHUCK_TEST_STUB_OWNER="+home)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		if _, err := io.ReadFull(out, make([]byte, 6)); err != nil {
			t.Fatal(err)
		}
		info, owner, err := inspectDashboard(home)
		if err != nil || owner != ownerLive || info.PID != cmd.Process.Pid {
			t.Fatalf("stub owner: %+v %v", info, err)
		}
		return info, cmd
	}
	home := t.TempDir()
	info, _ := start(home)
	done := make(chan error, 1)
	go func() { done <- stopDashboard(home, 600*time.Millisecond) }()
	time.Sleep(200 * time.Millisecond)
	successor := sleeperRecord(t, 4318)
	if err := writePidfile(home, successor); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, errDashboardChanged) {
		t.Fatalf("stop after replacement: %v", err)
	}
	stillRunning(t, info.PID)
	stillRunning(t, successor.PID)
	if now, _, _ := readPidfile(home); now != successor {
		t.Fatalf("the successor's record became %+v", now)
	}

	home = t.TempDir()
	info, _ = start(home)
	if err := stopDashboard(home, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if stat, err := runtime.ReadProcessStat(info.PID); err == nil && !stat.Exited {
		t.Fatal("reported a stop while the process still runs")
	}
	if _, ok, _ := readPidfile(home); ok {
		t.Fatal("the stopped dashboard's record remains")
	}
}

func TestCommandKeepsOriginalDashboard(t *testing.T) {
	for _, tc := range []struct {
		args        []string
		path, reply string
		code        int
	}{
		{[]string{"impl@app"}, "/api/archive/projects/app", `{"total":1,"results":[{"agent_id":"previous","role":"impl","project":"app"}]}`, 1},
		{[]string{"agent", "answer", "a", "--question-id", "q_1", "--field", "choice=a"}, "/api/sessions/a/transcript", pendingQuestionFixture, 3},
		{[]string{"task", "list", "--project", "app"}, "/api/projects", `{"app":{}}`, 3},
	} {
		t.Run(tc.args[0], func(t *testing.T) {
			var first, second atomic.Int32
			b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				second.Add(1)
				fmt.Fprint(w, "{}")
			}))
			defer b.Close()
			replacement := recordedTarget(t, b.Listener.Addr().(*net.TCPAddr).Port)
			home := filepath.Join(t.TempDir(), "home")
			t.Setenv("CHUCK_HOME", home)
			a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				first.Add(1)
				if r.URL.Path != tc.path {
					t.Errorf("unexpected %s", r.URL)
					return
				}
				if err := os.Remove(home); err != nil {
					t.Error(err)
				}
				if err := os.Symlink(replacement.home, home); err != nil {
					t.Error(err)
				}
				fmt.Fprint(w, tc.reply)
			}))
			defer a.Close()
			original := recordedTarget(t, a.Listener.Addr().(*net.TCPAddr).Port)
			if err := os.Symlink(original.home, home); err != nil {
				t.Fatal(err)
			}
			if code := Execute(tc.args); code != tc.code || first.Load() != 1 || second.Load() != 0 {
				t.Fatalf("exit %d, requests at A=%d B=%d", code, first.Load(), second.Load())
			}
		})
	}
}

// Another dashboard can take the port between discovery and connection, or
// between two requests. It answers health with the same version, and must
// receive no command on a first dial or a redial (TS-01.R55, INV §24).
func TestReplacedDashboardReceivesNoCommand(t *testing.T) {
	var commands atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close") // the next request must redial
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/followed", http.StatusTemporaryRedirect)
			return
		}
		commands.Add(1)
		_, _ = io.WriteString(w, `{"status":"ok","version":"dev"}`)
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	target := recordedTarget(t, port)
	client := target.operatorClient()
	if _, err := client.Request(t.Context(), http.MethodPost, "/api/x", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Request(t.Context(), http.MethodPost, "/redirect", map[string]any{}, nil); err == nil {
		t.Fatal("followed a redirect")
	}
	if commands.Load() != 1 {
		t.Fatalf("commands = %d", commands.Load())
	}

	replacement := sleeperRecord(t, port)
	for name, replace := range map[string]func() error{
		"withdrawn": func() error { return removePidfile(target.home) },
		"replaced":  func() error { return writePidfile(target.home, replacement) },
	} {
		if err := replace(); err != nil {
			t.Fatal(err)
		}
		for kind, c := range map[string]*operatorClient{"redial": client, "first dial": target.operatorClient()} {
			_, err := c.Request(t.Context(), http.MethodPost, "/api/x", map[string]any{}, nil)
			if operatorExitCode(err) != 3 || !strings.Contains(err.Error(), "nothing was sent") {
				t.Errorf("%s, %s: %v", name, kind, err)
			}
		}
		if _, _, err := postLaunch(target, launchBody{}); !errors.Is(err, errDashboardChanged) {
			t.Errorf("%s launch: %v", name, err)
		}
		if _, _, err := postResume(target, "a", nil); !errors.Is(err, errDashboardChanged) {
			t.Errorf("%s resume: %v", name, err)
		}
		if _, _, err := pipelineAPIRequest(target, http.MethodPost, "/api/pipeline-runs", nil); !errors.Is(err, errDashboardChanged) {
			t.Errorf("%s pipeline: %v", name, err)
		}
	}
	if commands.Load() != 1 {
		t.Fatalf("the replacement received %d commands", commands.Load()-1)
	}
}

// chuckProcess runs the real command against one disposable home.
type chuckProcess struct {
	t         *testing.T
	bin, home string
}

func (c chuckProcess) command(args ...string) *exec.Cmd {
	cmd := exec.Command(c.bin, args...)
	cmd.Env = append(os.Environ(), "HOME="+filepath.Dir(c.home), "CHUCK_HOME="+c.home, "CHUCK_RUNTIME_ROOT=")
	return cmd
}

func (c chuckProcess) run(args ...string) (string, error) {
	out, err := c.command(args...).CombinedOutput()
	return string(out), err
}

func (c chuckProcess) must(args ...string) string {
	c.t.Helper()
	out, err := c.run(args...)
	if err != nil {
		c.t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return out
}

func (c chuckProcess) record() pidInfo {
	info, _, _ := readPidfile(c.home)
	return info
}

// The real dashboard keeps one owner per home across competing starts, a taken
// port, Stop, an abrupt death and offline maintenance (FS-10.R37, TS-06.R47).
func TestDashboardOwnershipJourney(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "chuck")
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/AsaphNoam/Chuck/cmd/chuck").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	c := chuckProcess{t: t, bin: bin, home: filepath.Join(t.TempDir(), ".chuck")}
	t.Cleanup(func() { _, _ = c.run("dashboard", "stop") })
	startOn := func(port int) (string, error) {
		return c.run("dashboard", "start", "--detach", "--port", fmt.Sprint(port))
	}

	// A taken port publishes nothing and leaves the home free.
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := startOn(taken.Addr().(*net.TCPAddr).Port); err == nil {
		t.Fatalf("started on a taken port:\n%s", out)
	}
	_ = taken.Close()
	if _, ok, _ := readPidfile(c.home); ok || dashboardClaimHeld(c.home) {
		t.Fatal("a failed start still owns the home")
	}

	// Competing starts leave one dashboard, whichever wins.
	const starts = 6
	ports, outcomes := make([]int, starts), make(chan string, starts)
	for i := range ports {
		ports[i] = freePort(t)
	}
	for _, port := range ports {
		go func() {
			out, err := startOn(port)
			outcomes <- fmt.Sprintf("%v %s", err, out)
		}()
	}
	started := 0
	for range starts {
		out := <-outcomes
		if strings.Contains(out, "started pid=") {
			started++
		} else if !strings.Contains(out, "already running") && !strings.Contains(out, errDashboardBusy.Error()) {
			t.Errorf("unexpected outcome: %s", out)
		}
	}
	owner := c.record()
	if started != 1 {
		t.Fatalf("%d dashboards started", started)
	}
	answering := 0
	for _, port := range ports {
		if resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port)); err == nil {
			_ = resp.Body.Close()
			answering++
		}
	}
	if answering != 1 {
		t.Fatalf("%d dashboards answer", answering)
	}
	if out := c.must("dashboard", "start", "--port", fmt.Sprint(freePort(t))); !strings.Contains(out, fmt.Sprintf("already running pid=%d http://127.0.0.1:%d", owner.PID, owner.Port)) {
		t.Fatalf("second start:\n%s", out)
	}
	if info, err := os.Stat(pidfilePath(c.home)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("record mode: %v %v", info, err)
	}

	// A restored record still describes the first process exactly. Even
	// a competing claim in the restored home cannot authorize that PID.
	for _, locked := range []bool{false, true} {
		other := chuckProcess{t: t, bin: bin, home: t.TempDir()}
		if locked {
			recordThisProcess(t, other.home, owner.Port)
		}
		if err := writePidfile(other.home, owner); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"dashboard", "start", "--detach"}, {"agent", "list"}, {"dashboard", "stop"}} {
			if out, err := other.run(args...); err == nil || !strings.Contains(out, "cannot verify the dashboard") {
				t.Fatalf("copied record %v: %v %s", args, err, out)
			}
			stillRunning(t, owner.PID)
		}
	}

	// Maintenance is refused while it runs, even with its record gone, and
	// losing the record never admits a second dashboard.
	if out, err := c.run("reindex"); err == nil || !strings.Contains(out, "stop it before reindex") {
		t.Fatalf("reindex beside a dashboard: %v\n%s", err, out)
	}
	if err := removePidfile(c.home); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"reindex"}, {"dashboard", "start"}, {"dashboard", "stop"}} {
		if out, err := c.run(args...); err == nil || !strings.Contains(out, "another dashboard or reindex") {
			t.Fatalf("%v without a record: %v\n%s", args, err, out)
		}
	}
	if err := writePidfile(c.home, owner); err != nil {
		t.Fatal(err)
	}

	// An abrupt death releases the claim and leaves a record that proves it.
	if err := syscall.Kill(owner.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); dashboardClaimHeld(c.home) && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if c.record() != owner {
		t.Fatal("the abandoned record changed by itself")
	}
	if out, err := c.run("agent", "list"); err == nil || !strings.Contains(out, "no dashboard is running") {
		t.Fatalf("routed to a dead dashboard: %v\n%s", err, out)
	}
	c.must("reindex")

	// The home starts again, stops, and confirms the exit before saying so.
	port := freePort(t)
	if out, err := startOn(port); err != nil {
		t.Fatalf("restart: %v\n%s", err, out)
	}
	var health struct{ Status string }
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
	if err != nil || json.NewDecoder(resp.Body).Decode(&health) != nil || health.Status != "ok" {
		t.Fatalf("restarted dashboard: %v %+v", err, health)
	}
	_ = resp.Body.Close()
	pid := c.record().PID
	if out := c.must("dashboard", "stop"); !strings.Contains(out, fmt.Sprintf("stopped pid=%d", pid)) {
		t.Fatalf("stop:\n%s", out)
	}
	if stat, err := runtime.ReadProcessStat(pid); err == nil && !stat.Exited {
		t.Fatal("stop returned before the dashboard exited")
	}
	if _, ok, _ := readPidfile(c.home); ok || dashboardClaimHeld(c.home) {
		t.Fatal("the stopped dashboard still owns the home")
	}
	if out := c.must("dashboard", "stop"); !strings.Contains(out, "not running") {
		t.Fatalf("second stop:\n%s", out)
	}
}

// Programs the dashboard starts must not keep its home claimed after it ends.
func TestChildrenDoNotInheritTheClaim(t *testing.T) {
	home := t.TempDir()
	claim, err := claimDashboard(home)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	child := exec.CommandContext(ctx, "sleep", "60")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = child.Wait() }()
	claim.release()
	if dashboardClaimHeld(home) {
		t.Fatal("a child kept the claim")
	}
	next, err := claimDashboard(home)
	if err != nil {
		t.Fatal(err)
	}
	next.release()
}

func TestWithdrawalFailureDuringDrain(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("directory permissions require a non-root user")
	}
	home := t.TempDir()
	t.Setenv("CHUCK_HOME", home)
	store := config.NewWithHome(home)
	if err := store.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedIfAbsent(); err != nil {
		t.Fatal(err)
	}
	claim, err := claimDashboard(home)
	if err != nil {
		t.Fatal(err)
	}
	defer claim.release()
	st, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.DefaultConfig()
	cfg.Port = freePort(t)
	srv := server.New(store, st, runtime.NewRegistry(st), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ready := make(chan struct{})
	srv.OnReady = func() error {
		if err := claim.publish(cfg.Port); err != nil {
			return err
		}
		close(ready)
		return nil
	}
	srv.OnClosing = claim.withdraw
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Start(ctx) }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("startup: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("startup timeout")
	}
	target, err := recordedDashboard(store)
	if err != nil {
		t.Fatal(err)
	}
	addr := loopbackAddress(cfg.Port)
	active, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	active.SetDeadline(time.Now().Add(8 * time.Second))
	fmt.Fprintf(active, "POST /api/sessions HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\nExpect: 100-continue\r\nContent-Length: 10\r\n\r\n", addr)
	if line, err := bufio.NewReader(active).ReadString('\n'); err != nil || !strings.Contains(line, "100 Continue") {
		t.Fatalf("request not active: %q %v", line, err)
	}
	if err := os.Chmod(home, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(home, 0700)
	cancel()
	var replacement *net.TCPListener
	for until := time.Now().Add(3 * time.Second); ; {
		replacement, err = net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: cfg.Port})
		if err == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer replacement.Close()
	select {
	case err := <-done:
		t.Fatalf("server exited before drain: %v", err)
	default:
	}
	if info, ok, err := readPidfile(home); err != nil || !ok || info != target.info {
		t.Fatalf("expected stale record: %+v %v", info, err)
	}
	if _, err := target.client(time.Second).Get(target.url("/api/health")); !errors.Is(err, errDashboardChanged) {
		t.Errorf("request: %v", err)
	}
	replacement.SetDeadline(time.Now().Add(time.Second))
	conn, err := replacement.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(time.Second))
	if n, err := conn.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatalf("replacement read %d bytes: %v", n, err)
	}
	active.Close()
	if err := <-done; !errors.Is(err, os.ErrPermission) || claim.published == nil {
		t.Fatalf("withdrawal error lost: %v", err)
	}
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	claim.release()
	if _, ok, err := readPidfile(home); ok || err != nil {
		t.Fatalf("retry failed: %v", err)
	}
}
