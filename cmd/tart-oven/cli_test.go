package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"tart-oven/internal/auth"
	"testing"
)

func TestClientAddr(t *testing.T) {
	for in, want := range map[string]string{
		"127.0.0.1:9000": "127.0.0.1:9000",
		":9000":          "127.0.0.1:9000",
		"0.0.0.0:8080":   "127.0.0.1:8080",
		"[::]:9000":      "127.0.0.1:9000",
		"192.168.1.5:90": "192.168.1.5:90",
		"garbage":        defaultAddr,
	} {
		if got := clientAddr(in); got != want {
			t.Errorf("clientAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListenAddrReadsStateFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if got := listenAddr(path); got != defaultAddr {
		t.Errorf("missing file = %q", got)
	}
	os.WriteFile(path, []byte(`{"config":{"listen":"0.0.0.0:9100"}}`), 0o600)
	if got := listenAddr(path); got != "0.0.0.0:9100" {
		t.Errorf("listen = %q", got)
	}
}

func TestStatusAndVersionAgainstAServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/vms" {
			w.Write([]byte(`{"version":"9.9-dev1","vms":[]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &cli{url: srv.URL, client: srv.Client()}
	if got := c.version(); got != "9.9-dev1" {
		t.Fatalf("version = %q", got)
	}
	if code := c.status(); code != 0 {
		t.Fatalf("status = %d while running", code)
	}
	srv.Close()
	if c.running() {
		t.Fatal("running after the server closed")
	}
}

func TestUnknownCommandShowsUsage(t *testing.T) {
	if code := runCommand("frobnicate", filepath.Join(t.TempDir(), "state.json")); code != 2 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(usage, "open") || !strings.Contains(usage, "status") {
		t.Fatal("usage is missing commands")
	}
}

func TestVersionFallsBackToVMsForOlderServers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/vms" {
			w.Write([]byte(`{"version":"1.54"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &cli{url: srv.URL, client: srv.Client()}
	if got := c.version(); got != "1.54" {
		t.Fatalf("version = %q", got)
	}
}

func TestTokenCommandsManageAuthFile(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")
	c := newCLI(statePath)
	if hash, _ := auth.Load(filepath.Dir(statePath)); hash != "" {
		t.Fatal("token set before generate")
	}
	if err := c.token([]string{"generate"}); err != nil {
		t.Fatal(err)
	}
	first, _ := auth.Load(filepath.Dir(statePath))
	if first == "" {
		t.Fatal("generate stored nothing")
	}
	if err := c.token([]string{"rotate"}); err != nil {
		t.Fatal(err)
	}
	if second, _ := auth.Load(filepath.Dir(statePath)); second == "" || second == first {
		t.Fatal("rotate did not replace the hash")
	}
	if err := c.token([]string{"revoke"}); err != nil {
		t.Fatal(err)
	}
	if hash, _ := auth.Load(filepath.Dir(statePath)); hash != "" {
		t.Fatal("revoke left the token")
	}
	if err := c.token([]string{"bogus"}); err == nil {
		t.Fatal("unknown token command accepted")
	}
}

func TestHTTPSAndControlKey(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	os.WriteFile(statePath, []byte(`{"config":{"listen":"127.0.0.1:9443","tlsEnabled":true}}`), 0o600)
	if c := newCLI(statePath); !strings.HasPrefix(c.url, "https://127.0.0.1:9443") {
		t.Fatalf("url = %q", c.url)
	}

	key, _ := auth.NewControlKey(dir)
	var got string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Tart-Oven-Control")
	}))
	defer srv.Close()
	c := newCLI(statePath)
	c.url = srv.URL // self-signed httptest cert: must be accepted
	if err := c.post("/api/server/stop"); err != nil {
		t.Fatal(err)
	}
	if got != key {
		t.Fatalf("control header = %q", got)
	}
}

func TestUninstallUsageErrorExitsTwo(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	for _, args := range [][]string{{"--bogus"}, {"--all", "--force"}, {"web"}} {
		// A usage error returns before anything is removed or stopped.
		if code := runCommand("uninstall", state, args...); code != 2 {
			t.Errorf("uninstall %v: exit = %d, want 2", args, code)
		}
	}
	if !strings.Contains(usage, "uninstall [--all] [--yes]") {
		t.Fatal("usage does not list uninstall")
	}
}

func TestUninstallWordsSplitOffTheFlags(t *testing.T) {
	cases := []struct {
		name        string
		args        []string
		words, rest []string
	}{
		{"no flags", nil, nil, nil},
		{"command words", []string{"--all", "--yes"}, []string{"--all", "--yes"}, nil},
		{"state flag", []string{"-state", "/tmp/s.json"}, nil, []string{"-state", "/tmp/s.json"}},
		{"state with two dashes", []string{"--state=/tmp/s.json"}, nil, []string{"--state=/tmp/s.json"}},
		{"mixed", []string{"--all", "-state", "/tmp/s.json", "--yes"}, []string{"--all", "--yes"}, []string{"-state", "/tmp/s.json"}},
		{"state without a value is left to the flag set", []string{"--all", "-state"}, []string{"--all"}, []string{"-state"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			words, rest := uninstallWords(c.args)
			if strings.Join(words, " ") != strings.Join(c.words, " ") {
				t.Errorf("words = %q, want %q", words, c.words)
			}
			if strings.Join(rest, " ") != strings.Join(c.rest, " ") {
				t.Errorf("flags = %q, want %q", rest, c.rest)
			}
		})
	}
}

func TestRunningNamesDecodesServerList(t *testing.T) {
	body := `{"version":"2.5.0-dev1","vms":[
		{"name":"web","state":"running"},
		{"name":"idle","state":"stopped"},
		{"name":"build","state":"running","ip":"192.168.64.3"},
		{"name":"boot","state":"starting"},
		{"name":"halt","state":"stopping"}]}`
	got, err := runningNames(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "web,build,boot,halt" {
		t.Errorf("running = %q, want web, build, boot and halt", got)
	}
	if _, err := runningNames(strings.NewReader("not json")); err == nil {
		t.Error("a broken reply decoded without an error")
	}
	none, err := runningNames(strings.NewReader(`{"vms":[]}`))
	if err != nil || len(none) != 0 {
		t.Errorf("empty list = %q, %v", none, err)
	}
}

func TestRunningVMsFromServerAsksTheServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/vms" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"vms":[{"name":"web","state":"running"},{"name":"idle","state":"stopped"}]}`))
	}))
	defer srv.Close()
	c := &cli{statePath: filepath.Join(t.TempDir(), "state.json"), url: srv.URL, client: srv.Client()}
	// No process scan here: the real pgrep would see this machine's own Tart VMs.
	got, err := unionRunningVMs(c.runningVMsFromServer, noProcesses)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "web" {
		t.Errorf("running = %q, want web", got)
	}
}

func noProcesses() ([]string, error) { return nil, nil }

func TestTartRunPatternMatchesOnlyVMRuns(t *testing.T) {
	re := regexp.MustCompile(tartRunPattern)
	for _, line := range []string{
		"/Applications/tart.app/Contents/MacOS/tart run vm",
		"/opt/homebrew/bin/tart run vm",
		"/usr/local/bin/tart run --no-graphics build-vm",
	} {
		if !re.MatchString(line) {
			t.Errorf("%q should be a VM run", line)
		}
	}
	for _, line := range []string{
		"vim tartrun.txt",
		"/x/tart runner",
		"/usr/bin/tart-oven serve",
		"tart list",
	} {
		if re.MatchString(line) {
			t.Errorf("%q should not be a VM run", line)
		}
	}
}

func TestRunningVMsUnionsServerAndProcesses(t *testing.T) {
	server := func(names ...string) func() ([]string, error) {
		return func() ([]string, error) { return names, nil }
	}
	procs := func(pids ...string) func() ([]string, error) {
		return func() ([]string, error) { return pidNames(strings.Join(pids, "\n")), nil }
	}
	failing := func() ([]string, error) { return nil, errors.New("pgrep broke") }

	// A server with no VMs still lets a hand-started VM count.
	got, err := unionRunningVMs(server(), procs("77"))
	if err != nil || strings.Join(got, ",") != "(unnamed, pid 77)" {
		t.Errorf("empty server + one process = %q, %v", got, err)
	}
	got, err = unionRunningVMs(server("web"), procs("77"))
	if err != nil || strings.Join(got, ",") != "web,(unnamed, pid 77)" {
		t.Errorf("server web + one process = %q, %v", got, err)
	}
	// No server: the process scan stands alone.
	noServer := func() ([]string, error) { return nil, errors.New("connection refused") }
	got, err = unionRunningVMs(noServer, procs("12"))
	if err != nil || strings.Join(got, ",") != "(unnamed, pid 12)" {
		t.Errorf("no server + one process = %q, %v", got, err)
	}
	// A failing scan while the server answers must not look like "nothing running".
	if _, err := unionRunningVMs(server("web"), failing); err == nil {
		t.Error("a pgrep error was read as no VMs")
	}
	got, err = unionRunningVMs(server(), noProcesses)
	if err != nil || len(got) != 0 {
		t.Errorf("nothing anywhere = %q, %v", got, err)
	}
}

func TestUninstallStatePathFollowsTheSudoUser(t *testing.T) {
	statePath := "/var/root/.tart-oven/state.json"
	home := t.TempDir()
	lookup := func(name string) (int, string, error) {
		if name == "alice" {
			return 501, home, nil
		}
		return 0, "", errors.New("unknown user")
	}
	console := func(name string) func() (string, error) {
		return func() (string, error) { return name, nil }
	}
	noConsole := func() (string, error) { return "", errors.New("no console") }
	want := filepath.Join(home, ".tart-oven", "state.json")

	// Through sudo, SUDO_USER wins over the console owner.
	if got := uninstallStatePath(statePath, "alice", console("bob"), lookup); got != want {
		t.Errorf("sudo user: state = %q, want %q", got, want)
	}
	// Without SUDO_USER (run as root from a login), the console owner's home is used.
	if got := uninstallStatePath(statePath, "", console("alice"), lookup); got != want {
		t.Errorf("console owner: state = %q, want %q", got, want)
	}
	// No user at all, or a user with no account, keeps the given path.
	if got := uninstallStatePath(statePath, "", noConsole, lookup); got != statePath {
		t.Errorf("no user: state = %q, want %q", got, statePath)
	}
	if got := uninstallStatePath(statePath, "ghost", noConsole, lookup); got != statePath {
		t.Errorf("unknown user: state = %q, want %q", got, statePath)
	}
}

func TestIsTerminalIsAnIoctlNotAFileMode(t *testing.T) {
	// /dev/null is a character device, so a mode check says yes. Only the
	// ioctl knows it is not a terminal.
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Skip(err)
	}
	defer null.Close()
	if isTerminal(null) {
		t.Error("/dev/null was read as a terminal")
	}
	file, err := os.Create(filepath.Join(t.TempDir(), "plain"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if isTerminal(file) {
		t.Error("a regular file was read as a terminal")
	}
	if isTerminal(nil) {
		t.Error("nil was read as a terminal")
	}
	// The controlling terminal is a positive case when the tests run from a
	// Terminal window. Without one (CI, no tty), there is nothing to check.
	tty, err := os.Open("/dev/tty")
	if err != nil {
		t.Skip("no controlling terminal for the positive case")
	}
	defer tty.Close()
	if !isTerminal(tty) {
		t.Error("the controlling terminal was not read as a terminal")
	}
}

func TestRunningVMsFromServerRefusesAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "token required", http.StatusUnauthorized)
	}))
	defer srv.Close()
	c := &cli{statePath: filepath.Join(t.TempDir(), "state.json"), url: srv.URL, client: srv.Client()}
	if _, err := c.runningVMsFromServer(); err == nil {
		t.Fatal("a 401 from the server was read as a VM list")
	}
}

func TestPidNamesUsePlaceholders(t *testing.T) {
	got := pidNames("4312\n4480\n")
	if strings.Join(got, "; ") != "(unnamed, pid 4312); (unnamed, pid 4480)" {
		t.Errorf("names = %q", got)
	}
	if len(pidNames("")) != 0 {
		t.Error("no pids should give no names")
	}
}
