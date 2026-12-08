package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"tart-oven/internal/auth"
)

const (
	agentLabel  = "com.tartoven.agent"
	agentPlist  = "/Library/LaunchAgents/com.tartoven.agent.plist"
	defaultAddr = "127.0.0.1:9000"
)

const usage = `Usage: tart-oven [command]

Commands:
  (none), serve   run the server in the foreground (what the LaunchAgent does)
  start           start the server in the background
  stop            stop the server
  restart         restart the server
  status          show whether the server is running
  open            start the server if needed, then open the dashboard
  token generate  create (or rotate) the dashboard access token; printed once
  token revoke    remove the token so the dashboard needs no login
  token status    show whether a token is set
  token agent create <name>   create an agent-scope token (limited to /api/agent/*); printed once
  token agent list            list agent tokens
  token agent revoke <name>   remove an agent token
  run-app <vm> <App.app>   copy a built app into the VM's shared folder, start it in the
                           guest's logged-in session, and print the first seconds of its log
  crash-reports <vm> [app]   list the VM's crash reports, newest first
  crash-report <vm> <file>    print one crash report from the VM
  mcp             serve the agent API to an AI client over stdio (MCP); see README
  uninstall [--all] [--yes]   remove Tart Oven from this Mac (run with sudo); --all also deletes every VM and the image cache
  help            show this help

Flags (serve only):
  -listen host:port   address to bind (overrides config)
  -state path         path to state.json
  -version            print version and exit
`

// cli carries what the client commands need: where the server listens and
// how to reach launchd.
type cli struct {
	statePath string
	url       string
	client    *http.Client
}

func newCLI(statePath string) *cli {
	scheme := "http"
	transport := &http.Transport{}
	if tlsEnabled(statePath) {
		scheme = "https"
		// The CLI only ever talks to this host's own server, which may use
		// a self-signed certificate, so the chain is not verified here.
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &cli{
		statePath: statePath,
		url:       scheme + "://" + clientAddr(listenAddr(statePath)),
		client:    &http.Client{Timeout: 3 * time.Second, Transport: transport},
	}
}

// post sends a control request (stop, restart). The control key proves this
// is a local process of the same user, so it works while a token is set.
func (c *cli) post(path string) error {
	req, err := http.NewRequest(http.MethodPost, c.url+path, nil)
	if err != nil {
		return err
	}
	if key := auth.ReadControlKey(filepath.Dir(c.statePath)); key != "" {
		req.Header.Set("X-Tart-Oven-Control", key)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return errors.New("the server refused the request (401); it may predate token support, restart it with launchctl")
	}
	return nil
}

// tlsEnabled reports whether state.json turns HTTPS on.
func tlsEnabled(statePath string) bool {
	data, err := os.ReadFile(statePath)
	if err != nil {
		return false
	}
	var p struct {
		Config struct {
			TLSEnabled bool `json:"tlsEnabled"`
		} `json:"config"`
	}
	return json.Unmarshal(data, &p) == nil && p.Config.TLSEnabled
}

// token handles `tart-oven token generate|rotate|revoke|status`. It edits
// auth.json beside state.json, which the running server notices on its own,
// so it works whether or not the server is up and needs no existing token.
func (c *cli) token(args []string) error {
	dir := filepath.Dir(c.statePath)
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "generate", "rotate":
		tok, err := auth.NewToken()
		if err != nil {
			return err
		}
		if err := auth.Save(dir, auth.Hash(tok)); err != nil {
			return err
		}
		fmt.Println("New dashboard access token (shown once, store it safely):")
		fmt.Println()
		fmt.Println("  " + tok)
		fmt.Println()
		fmt.Println("All earlier tokens and signed-in browsers stop working.")
	case "agent":
		return c.agentToken(dir, args[1:])
	case "revoke":
		if err := auth.Remove(dir); err != nil {
			return err
		}
		if err := auth.RemoveAgentTokens(dir); err != nil {
			return err
		}
		fmt.Println("Access token removed; the dashboard no longer asks for a login.")
	case "status":
		if hash, err := auth.Load(dir); err != nil {
			fmt.Println("Access token file is damaged; the dashboard is locked. Run `tart-oven token generate` or `token revoke`.")
		} else if hash != "" {
			fmt.Println("Access token is set.")
		} else {
			fmt.Println("No access token; the dashboard needs no login.")
		}
	default:
		return fmt.Errorf("unknown token command %q (use generate, rotate, revoke, status or agent)", sub)
	}
	return nil
}

// agentToken handles `tart-oven token agent create|list|revoke`. Agent tokens
// only open /api/agent/* and only matter next to a dashboard token, so create
// refuses to run without one.
func (c *cli) agentToken(dir string, args []string) error {
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "create":
		if len(args) < 2 {
			return errors.New("usage: tart-oven token agent create <name>")
		}
		if hash, err := auth.Load(dir); err != nil || hash == "" {
			return errors.New("set the dashboard access token first (tart-oven token generate): agent tokens only limit access when a login is required")
		}
		tok, err := auth.AddAgentToken(dir, args[1])
		if err != nil {
			return err
		}
		fmt.Printf("New agent token %q (shown once, store it safely):\n\n  %s\n\n", args[1], tok)
		fmt.Println("It can only use /api/agent/*. Turn on Configuration > Add-Ons > Display agentic AI features, then Allow AI agents to lease VMs in Agentic AI access, and save.")
	case "list":
		tokens, err := auth.LoadAgentTokens(dir)
		if err != nil {
			return err
		}
		if len(tokens) == 0 {
			fmt.Println("No agent tokens.")
		}
		for _, t := range tokens {
			fmt.Printf("%-24s created %s\n", t.Name, t.CreatedAt.Local().Format("2006-01-02 15:04"))
		}
	case "revoke":
		if len(args) < 2 {
			return errors.New("usage: tart-oven token agent revoke <name>")
		}
		if err := auth.RevokeAgentToken(dir, args[1]); err != nil {
			return err
		}
		fmt.Printf("Agent token %q removed.\n", args[1])
	default:
		return fmt.Errorf("unknown agent token command %q (use create, list or revoke)", sub)
	}
	return nil
}

// runAppClientTimeout is longer than the server's own run-app limit, so the
// server, not this client, decides when a run has taken too long.
const runAppClientTimeout = 3 * time.Minute

// runApp handles `run-app <vm> <App.app>`: the running server copies the app
// into the VM's shared folder and starts it there, then sends back the pid and
// the first seconds of its log, which are written to out.
func (c *cli) runApp(args []string, out io.Writer) error {
	if len(args) != 2 {
		return errors.New("usage: tart-oven run-app <vm> <path/to/App.app>")
	}
	appPath, err := filepath.Abs(args[1])
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]string{"name": args[0], "appPath": appPath})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, c.url+"/api/vm/run-app", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := auth.ReadControlKey(filepath.Dir(c.statePath)); key != "" {
		req.Header.Set("X-Tart-Oven-Control", key)
	}
	client := &http.Client{Timeout: runAppClientTimeout, Transport: c.client.Transport}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return errors.New("the server refused the request (401); the dashboard token may be set, so run-app needs the local control key")
	}
	var reply struct {
		OK      bool   `json:"ok"`
		Pid     int    `json:"pid"`
		Running bool   `json:"running"`
		Log     string `json:"log"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		return fmt.Errorf("the server answered with HTTP %d and no usable reply", resp.StatusCode)
	}
	if !reply.OK {
		if reply.Error == "" {
			reply.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return errors.New(reply.Error)
	}
	fmt.Fprintf(out, "started %s on %s (pid %d)\n", filepath.Base(appPath), args[0], reply.Pid)
	if !reply.Running {
		fmt.Fprintln(out, "it had stopped by the time of the check; its log is below")
	}
	if reply.Log != "" {
		fmt.Fprint(out, reply.Log)
		if !strings.HasSuffix(reply.Log, "\n") {
			fmt.Fprintln(out)
		}
	}
	return nil
}

// runCommand dispatches a client subcommand and returns the process exit code.
func runCommand(cmd, statePath string, args ...string) int {
	c := newCLI(statePath)
	var err error
	switch cmd {
	case "run-app":
		err = c.runApp(args, os.Stdout)
	case "crash-reports":
		err = c.runCrashReports(args, os.Stdout)
	case "crash-report":
		err = c.runCrashReport(args, os.Stdout)
	case "start":
		err = c.start()
	case "stop":
		err = c.stop()
	case "restart":
		err = c.restart()
	case "status":
		return c.status()
	case "open":
		if err = c.start(); err == nil {
			err = exec.Command("open", c.url).Run()
		}
	case "token":
		err = c.token(args)
	case "uninstall":
		all, yes, uerr := uninstallArgs(args)
		if uerr != nil {
			fmt.Fprintln(os.Stderr, uerr)
			return 2
		}
		err = newUninstall(statePath, all, yes).uninstall()
	case "mcp":
		return runMCP(statePath)
	case "help", "-h", "--help":
		fmt.Print(usage)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "tart-oven: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tart-oven:", err)
		return 1
	}
	return 0
}

// newUninstall wires the uninstall to this Mac. When run through sudo, the
// server is reached through the sudo user's own state.json, because sudo may
// leave HOME at /var/root and the server could listen on a custom port.
func newUninstall(statePath string, all, yes bool) *selfUninstall {
	sudoUser := os.Getenv("SUDO_USER")
	c := newCLI(uninstallStatePath(statePath, sudoUser, consoleOwner, lookupAccount))
	return &selfUninstall{
		all:         all,
		yes:         yes,
		terminal:    isTerminal(os.Stdin),
		in:          os.Stdin,
		out:         os.Stdout,
		euid:        os.Geteuid(),
		sudoUser:    sudoUser,
		consoleUser: consoleOwner,
		lookupUser:  lookupAccount,
		run: func(name string, args ...string) error {
			return exec.Command(name, args...).Run()
		},
		runningVMs: c.runningVMs,
		stopServer: func() error {
			if c.running() {
				return c.stop()
			}
			return nil
		},
	}
}

// uninstallStatePath picks the state.json the uninstall reads. The user is
// SUDO_USER, else the console owner, resolved once; that user's home holds the
// server's state. If no user or no home is found, statePath is kept.
func uninstallStatePath(statePath, sudoUser string, consoleUser func() (string, error), lookup func(string) (int, string, error)) string {
	name := sudoUser
	if name == "" && consoleUser != nil {
		name, _ = consoleUser()
	}
	if name == "" {
		return statePath
	}
	if _, home, err := lookup(name); err == nil && home != "" {
		return filepath.Join(home, ".tart-oven", "state.json")
	}
	return statePath
}

// isTerminal reports whether f is a terminal. It asks the kernel with TIOCGETA,
// which only succeeds on a tty; a character device such as /dev/null does not pass.
func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return false
	}
	var tty bool
	rc.Control(func(fd uintptr) {
		var t syscall.Termios
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCGETA, uintptr(unsafe.Pointer(&t)))
		tty = errno == 0
	})
	return tty
}

// consoleOwner names the user who owns /dev/console, the one logged in at the desk.
func consoleOwner() (string, error) {
	fi, err := os.Stat("/dev/console")
	if err != nil {
		return "", err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("cannot read the owner of /dev/console")
	}
	acc, err := user.LookupId(strconv.FormatUint(uint64(st.Uid), 10))
	if err != nil {
		return "", err
	}
	return acc.Username, nil
}

// lookupAccount returns the numeric uid and home folder of a user account.
func lookupAccount(name string) (int, string, error) {
	acc, err := user.Lookup(name)
	if err != nil {
		return 0, "", err
	}
	uid, err := strconv.Atoi(acc.Uid)
	if err != nil {
		return 0, "", err
	}
	return uid, acc.HomeDir, nil
}

// runningVMs lists the running VMs. It asks the server and also looks for Tart
// processes, so a VM started by hand (under ~/.tart, say) is seen too. When the
// server does not answer, the processes are the only source.
func (c *cli) runningVMs() ([]string, error) {
	return unionRunningVMs(c.runningVMsFromServer, runningVMsFromProcesses)
}

// unionRunningVMs joins the server's list with the process scan. A server that
// does not answer means the process scan stands alone. An error from the scan
// when the server did answer is returned, so the uninstall check fails closed.
func unionRunningVMs(fromServer, fromProcesses func() ([]string, error)) ([]string, error) {
	names, err := fromServer()
	if err != nil {
		return fromProcesses()
	}
	procs, err := fromProcesses()
	if err != nil {
		return nil, err
	}
	return append(names, procs...), nil
}

// runningVMsFromServer reads GET /api/vms and returns the names of the VMs
// that have a live Tart process (see runningNames for the states counted).
func (c *cli) runningVMsFromServer() ([]string, error) {
	req, err := http.NewRequest(http.MethodGet, c.url+"/api/vms", nil)
	if err != nil {
		return nil, err
	}
	if key := auth.ReadControlKey(filepath.Dir(c.statePath)); key != "" {
		req.Header.Set("X-Tart-Oven-Control", key)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from /api/vms", resp.StatusCode)
	}
	return runningNames(resp.Body)
}

// runningNames decodes a /api/vms reply and returns the names of the VMs that
// have a live Tart process: state "running", "starting" or "stopping". A
// "starting" or "stopping" VM still has its tart process, so the uninstall
// check must see it. "stopped" and any other state do not count.
func runningNames(body io.Reader) ([]string, error) {
	var reply struct {
		VMs []struct {
			Name  string `json:"name"`
			State string `json:"state"`
		} `json:"vms"`
	}
	if err := json.NewDecoder(body).Decode(&reply); err != nil {
		return nil, err
	}
	var names []string
	for _, vm := range reply.VMs {
		switch vm.State {
		case "running", "starting", "stopping":
			names = append(names, vm.Name)
		}
	}
	return names, nil
}

// tartRunPattern matches a command line that runs a VM: "tart run" as its own
// word, whether tart is the app bundle's binary or a Homebrew one. "tartrun.txt"
// and "tart runner" do not match. It is an extended regular expression for pgrep -f.
const tartRunPattern = `(^|/)tart run( |$)`

// runningVMsFromProcesses is the fallback without a server. It finds Tart
// processes that run a VM. The VM names are not known, so each one is named by pid.
func runningVMsFromProcesses() ([]string, error) {
	out, err := exec.Command("pgrep", "-f", tartRunPattern).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil, nil // pgrep found no match
		}
		return nil, err
	}
	return pidNames(string(out)), nil
}

// pidNames turns pgrep's output (one pid per line) into placeholder names.
func pidNames(out string) []string {
	var names []string
	for _, pid := range strings.Fields(out) {
		names = append(names, "(unnamed, pid "+pid+")")
	}
	return names
}

// listenAddr reads the configured listen address from state.json.
func listenAddr(statePath string) string {
	data, err := os.ReadFile(statePath)
	if err != nil {
		return defaultAddr
	}
	var p struct {
		Config struct {
			Listen string `json:"listen"`
		} `json:"config"`
	}
	if json.Unmarshal(data, &p) != nil || strings.TrimSpace(p.Config.Listen) == "" {
		return defaultAddr
	}
	return strings.TrimSpace(p.Config.Listen)
}

// clientAddr turns a listen address into one a client can dial: a wildcard
// or empty host becomes the loopback address.
func clientAddr(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return defaultAddr
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// version returns the running server's version, or "" when it doesn't answer.
func (c *cli) version() string {
	// /api/health needs no token; servers older than token support only have /api/vms.
	for _, path := range []string{"/api/health", "/api/vms"} {
		resp, err := c.client.Get(c.url + path)
		if err != nil {
			return ""
		}
		var s struct {
			Version string `json:"version"`
		}
		ok := resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&s) == nil
		resp.Body.Close()
		if ok {
			if s.Version == "" {
				return "unknown"
			}
			return s.Version
		}
	}
	return ""
}

func (c *cli) running() bool { return c.version() != "" }

// waitFor polls until the server's reachability matches want.
func (c *cli) waitFor(want bool, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if c.running() == want {
			return true
		}
		time.Sleep(500 * time.Millisecond)
	}
	return c.running() == want
}

func launchctl(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "launchctl", args...).CombinedOutput()
	if ctx.Err() != nil {
		return string(out), fmt.Errorf("launchctl %s timed out", args[0])
	}
	return string(out), err
}

func agentTarget() string { return fmt.Sprintf("gui/%d/%s", os.Getuid(), agentLabel) }

// agentDisabled reports whether "Launch at login" is off, which also stops
// launchd from loading the job by hand.
func agentDisabled() bool {
	out, err := launchctl("print-disabled", fmt.Sprintf("gui/%d", os.Getuid()))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, `"`+agentLabel+`"`) && strings.Contains(line, "disabled") {
			return true
		}
	}
	return false
}

func (c *cli) start() error {
	if v := c.version(); v != "" {
		fmt.Printf("Tart Oven %s is already running at %s\n", v, c.url)
		return nil
	}
	if _, err := os.Stat(agentPlist); err == nil && !agentDisabled() {
		if _, err := launchctl("print", agentTarget()); err == nil {
			// Loaded but not answering: kick it. bootout + bootstrap also
			// clears a crash-loop throttle and re-registers a replaced binary.
			launchctl("bootout", agentTarget())
		}
		if out, err := launchctl("bootstrap", fmt.Sprintf("gui/%d", os.Getuid()), agentPlist); err != nil {
			return fmt.Errorf("launchctl bootstrap failed: %v %s", err, strings.TrimSpace(out))
		}
	} else if err := c.spawn(); err != nil {
		return err
	}
	if !c.waitFor(true, 20*time.Second) {
		return fmt.Errorf("started, but nothing answers at %s yet; check %s", c.url, logHint())
	}
	fmt.Printf("Tart Oven %s is running at %s\n", c.version(), c.url)
	return nil
}

// spawn starts the server detached from this terminal, for source builds and
// for hosts where the LaunchAgent is turned off.
func (c *cli) spawn() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logPath := filepath.Join(filepath.Dir(c.statePath), "server.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer logFile.Close()
	cmd := exec.Command(exe, "serve", "-state", c.statePath)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	fmt.Printf("Started without launchd (log: %s)\n", logPath)
	return cmd.Process.Release()
}

func (c *cli) stop() error {
	if c.running() {
		if err := c.post("/api/server/stop"); err != nil {
			return err
		}
		if !c.waitFor(false, 10*time.Second) {
			return errors.New("the server is still answering after a stop request")
		}
	} else {
		launchctl("bootout", agentTarget()) // a crash-looping job counts as stopped too
	}
	fmt.Println("Tart Oven is stopped")
	return nil
}

func (c *cli) restart() error {
	if !c.running() {
		return c.start()
	}
	if err := c.post("/api/server/restart"); err != nil {
		return err
	}
	time.Sleep(time.Second) // the server re-execs itself after replying
	if !c.waitFor(true, 20*time.Second) {
		return fmt.Errorf("nothing answers at %s after the restart; check %s", c.url, logHint())
	}
	fmt.Printf("Tart Oven %s restarted at %s\n", c.version(), c.url)
	return nil
}

// status prints the server state; exit code 0 when running, 3 when stopped.
func (c *cli) status() int {
	if v := c.version(); v != "" {
		fmt.Printf("Tart Oven %s is running at %s\n", v, c.url)
		return 0
	}
	fmt.Printf("Tart Oven is not running (expected at %s)\n", c.url)
	if out, err := launchctl("print", agentTarget()); err == nil && strings.Contains(out, "last exit code") {
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "last exit code") {
				fmt.Println("LaunchAgent", strings.TrimSpace(line))
			}
		}
	}
	return 3
}

func logHint() string {
	if _, err := os.Stat(agentPlist); err == nil {
		return "/Users/Shared/tart-oven.err.log"
	}
	return "~/.tart-oven/server.log"
}
