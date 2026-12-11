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

func main() {
	var (
		socket = flag.String("socket", "", "Unix socket path (default: $SHELLPILOT_SOCK or config)")
		ping   = flag.Bool("ping", false, "ping the daemon instead of predicting")
		buffer = flag.String("buffer", "", "current input buffer")
		cwd    = flag.String("cwd", "", "current directory reported to the daemon")
		last   = flag.String("last", "", "last command")
		exit   = flag.Int("exit", 0, "exit status of the last command")
	)
	flag.Parse()

	path := *socket
	if path == "" {
		path = config.DefaultSocketPath()
	}

	req := protocol.Request{Kind: protocol.KindPredict}
	if *ping {
		req.Kind = protocol.KindPing
	} else {
		req.Shell = "zsh"
		req.Buffer = *buffer
		req.Cwd = *cwd
		req.LastCommand = *last
		req.LastExit = *exit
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
	if !*ping {
		fmt.Print(resp.Suggestion)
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
