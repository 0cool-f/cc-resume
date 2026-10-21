package main

import (
	"errors"
	"io"
	"os/exec"
)

// runChild runs `bin --resume <id>` in cwd with the given standard streams,
// waits for it and returns its exit code; an error is returned only when the
// process could not be started or waited for.
func runChild(bin, cwd, id string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	cmd := exec.Command(bin, "--resume", id)
	cmd.Dir = cwd
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &ee):
		return ee.ExitCode(), nil
	}
	return 0, err
}
