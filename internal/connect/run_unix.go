//go:build unix

package connect

import "syscall"

// Run replaces ssc with ssh, so that terminal, signals and exit code are its own.
func Run(program string, args, env []string) (int, error) {
	return 0, syscall.Exec(program, append([]string{"ssh"}, args...), env) //nolint:gosec // the user's own call
}
