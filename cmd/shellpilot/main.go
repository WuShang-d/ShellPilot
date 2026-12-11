// Command shellpilot is the client other code and humans use to talk to the
// daemon. The Zsh adapter shells out to it; it is also handy for debugging.
//
// It exits 0 and prints the suggestion on stdout for a successful predict,
// including the empty string for "nothing to suggest". Any connection or daemon
// error exits nonzero with a message on stderr, so callers can tell "no
// suggestion" apart from "daemon unreachable" if they care to.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/WuShang-d/ShellPilot/internal/config"
	"github.com/WuShang-d/ShellPilot/internal/protocol"
)

type stringList []string

func (s *stringList) String() string { return fmt.Sprint([]string(*s)) }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func main() {
	var recent stringList
	var (
		configPath      = flag.String("config", "", "path to config.toml (default: ~/.config/shellpilot/config.toml)")
		socket          = flag.String("socket", "", "override Unix socket path")
		ping            = flag.Bool("ping", false, "ping the daemon instead of predicting")
		stats           = flag.Bool("stats", false, "show local aggregate feedback")
		shellWire       = flag.Bool("shell-wire", false, "prefix successful prediction output with a delivery marker")
		id              = flag.String("id", "", "request/suggestion id")
		session         = flag.String("session", "", "shell session id")
		sequence        = flag.Uint64("seq", 0, "monotonic request sequence within the shell session")
		shell           = flag.String("shell", "zsh", "calling shell")
		buffer          = flag.String("buffer", "", "current input buffer")
		cwd             = flag.String("cwd", "", "current directory reported to the daemon")
		last            = flag.String("last", "", "last command")
		exit            = flag.Int("exit", 0, "exit status of the last command")
		previousID      = flag.String("previous-id", "", "previous suggestion id")
		previousOutcome = flag.String("previous-outcome", "", "accepted or ignored")
	)
	flag.Var(&recent, "recent", "recent command (repeatable)")
	flag.Parse()

	if *ping && *stats {
		fmt.Fprintln(os.Stderr, "--ping and --stats are mutually exclusive")
		os.Exit(2)
	}
	if *shellWire && (*ping || *stats) {
		fmt.Fprintln(os.Stderr, "--shell-wire is only valid for predictions")
		os.Exit(2)
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}
	path := *socket
	if path == "" {
		path = cfg.Daemon.Socket
	}

	req := protocol.Request{ID: *id, Kind: protocol.KindPredict}
	switch {
	case *ping:
		req.Kind = protocol.KindPing
	case *stats:
		req.Kind = protocol.KindStats
	default:
		req.Shell = *shell
		req.SessionID = *session
		req.Sequence = *sequence
		req.Buffer = *buffer
		req.Cwd = *cwd
		req.LastCommand = *last
		req.LastExit = *exit
		req.RecentCommands = append([]string(nil), recent...)
		req.PreviousSuggestionID = *previousID
		req.PreviousOutcome = protocol.Outcome(*previousOutcome)
	}

	resp, err := roundTrip(path, req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if resp.Error != "" {
		fmt.Fprintln(os.Stderr, resp.Error)
		os.Exit(1)
	}
	if *stats {
		printStats(resp.Stats)
	} else if !*ping {
		if *shellWire {
			fmt.Print("\x1e") // explicit daemon-delivery acknowledgement for adapters
		}
		fmt.Print(resp.Suggestion)
	}
}

func printStats(s *protocol.FeedbackStats) {
	if s == nil || !s.Enabled {
		fmt.Println("local feedback: disabled")
		return
	}
	resolved := s.Accepted + s.Ignored
	rate := 0.0
	if resolved > 0 {
		rate = 100 * float64(s.Accepted) / float64(resolved)
	}
	fmt.Println("local feedback: enabled")
	fmt.Printf("shown: %d (rule %d, llm %d)\n", s.Shown, s.RuleShown, s.LLMShown)
	fmt.Printf("accepted: %d\n", s.Accepted)
	fmt.Printf("ignored: %d\n", s.Ignored)
	fmt.Printf("unresolved candidates: %d\n", s.Unresolved)
	fmt.Printf("acceptance rate: %.1f%% of resolved suggestions\n", rate)
	switch {
	case s.LatencySamples == 0:
		fmt.Println("median latency bucket: n/a")
	case s.MedianLatencyOverflow:
		fmt.Printf("median latency bucket: >%dms\n", s.MedianLatencyMS)
	default:
		fmt.Printf("median latency bucket: <=%dms\n", s.MedianLatencyMS)
	}
}

func roundTrip(path string, req protocol.Request) (protocol.Response, error) {
	conn, err := net.DialTimeout("unix", path, 2*time.Second)
	if err != nil {
		return protocol.Response{}, fmt.Errorf("connect %s: %w", path, err)
	}
	defer conn.Close()

	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return protocol.Response{}, err
	}

	// The daemon answers with one line then closes; a generous read deadline
	// keeps a wedged daemon from hanging the shell.
	conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	var resp protocol.Response
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return protocol.Response{}, err
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		return protocol.Response{}, err
	}
	return resp, nil
}
