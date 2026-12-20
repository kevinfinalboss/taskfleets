package runner

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Environment the controller sets on a step's container.
const (
	// EnvMask lists, comma-separated, the variables whose values are hidden.
	EnvMask = "TF_MASK"
	// EnvOutputs is the file a step writes key=value lines to.
	EnvOutputs = "TF_OUTPUTS"
)

// TerminationLog is where Kubernetes reads the message a container leaves
// when it ends; the controller reads the outputs from it.
const TerminationLog = "/dev/termination-log"

// Limits of what a step can hand on: Kubernetes keeps 4 KiB of the
// termination message.
const (
	maxOutputs     = 32
	maxMessageSize = 4096
)

var outputKey = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,62}$`)

// Message is what a step leaves in its termination log.
type Message struct {
	Outputs map[string]string `json:"outputs,omitempty"`
	// Dropped explains outputs that did not fit or were invalid.
	Dropped string `json:"dropped,omitempty"`
}

// Exec runs args as the step's command and returns its exit code.
func Exec(args []string) int {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "taskfleets exec: no command")
		return 2
	}
	var secrets []string
	for name := range strings.SplitSeq(os.Getenv(EnvMask), ",") {
		if v := os.Getenv(strings.TrimSpace(name)); v != "" {
			secrets = append(secrets, v)
		}
	}
	stdout := NewMasker(os.Stdout, secrets)
	stderr := NewMasker(os.Stderr, secrets)
	stop := make(chan struct{})
	go stdout.FlushEvery(300*time.Millisecond, stop)
	go stderr.FlushEvery(300*time.Millisecond, stop)

	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	// the masker hides secrets in what the step prints; its own variables
	// are no secret
	cmd.Env = os.Environ()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	code := 0
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "taskfleets exec: %v\n", err)
		code = 127
	} else {
		go func() {
			for s := range signals {
				_ = cmd.Process.Signal(s)
			}
		}()
		err := cmd.Wait()
		var exit *exec.ExitError
		switch {
		case errors.As(err, &exit):
			code = exit.ExitCode()
			if code < 0 {
				code = 128 + int(syscall.SIGKILL)
			}
		case err != nil:
			fmt.Fprintf(os.Stderr, "taskfleets exec: %v\n", err)
			code = 1
		}
	}
	signal.Stop(signals)
	close(stop)
	_ = stdout.Flush()
	_ = stderr.Flush()

	if path := os.Getenv(EnvOutputs); path != "" {
		if err := writeMessage(path, TerminationLog, secrets); err != nil {
			fmt.Fprintf(os.Stderr, "taskfleets exec: outputs: %v\n", err)
		}
	}
	return code
}

// writeMessage reads the outputs file and writes the termination message.
func writeMessage(outputs, termination string, secrets []string) error {
	f, err := os.Open(outputs)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	msg := ReadOutputs(io.LimitReader(f, 1<<20), secrets)
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return os.WriteFile(termination, b, 0o644)
}

// ReadOutputs parses key=value lines, keeping what fits in a termination
// message. Secret values are masked here too: outputs end up in the Run's
// status, which more people can read than the logs.
func ReadOutputs(r io.Reader, secrets []string) Message {
	msg := Message{Outputs: map[string]string{}}
	var dropped []string
	size := len(`{"outputs":{}}`)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 64*1024)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || !outputKey.MatchString(key) {
			dropped = append(dropped, "invalid line")
			continue
		}
		for _, s := range secrets {
			if len(s) >= minSecret {
				value = strings.ReplaceAll(value, s, Masked)
			}
		}
		_, exists := msg.Outputs[key]
		entry := len(key) + len(value) + 8
		if !exists && (len(msg.Outputs) >= maxOutputs || size+entry > maxMessageSize-200) {
			dropped = append(dropped, key)
			continue
		}
		if !exists {
			size += entry
		}
		msg.Outputs[key] = value
	}
	if len(dropped) > 0 {
		msg.Dropped = fmt.Sprintf("%d outputs left out (too many, too long or invalid): %s", len(dropped), strings.Join(firstN(dropped, 5), ", "))
	}
	if len(msg.Outputs) == 0 {
		msg.Outputs = nil
	}
	return msg
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ParseMessage reads a termination message; anything else gives no outputs.
func ParseMessage(s string) Message {
	var m Message
	if json.Unmarshal([]byte(s), &m) != nil {
		return Message{}
	}
	return m
}

// InstallTools copies this binary into dir, for the step's container to run.
func InstallTools(dir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dir+"/taskfleets", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
