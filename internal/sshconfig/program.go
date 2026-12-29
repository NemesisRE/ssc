package sshconfig

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// PreferNativeSSH makes ssc and all it starts use an ssh that is made for Windows. The one
// of Git, MSYS2 or Cygwin comes first in their shells. It has other paths, finds no pipe
// and therefore neither the logins that ssc keeps open nor the agent of Windows. Without
// another ssh, or on other systems, nothing changes.
func PreferNativeSSH() {
	if runtime.GOOS != "windows" {
		return
	}
	path := os.Getenv("PATH")
	system := filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenSSH")
	dir := nativeSSH(filepath.SplitList(path), system)
	if dir == "" {
		return
	}
	_ = os.Setenv("PATH", dir+string(filepath.ListSeparator)+path)
	// The agent of such a shell has a socket that only its own programs can open.
	if s := os.Getenv("SSH_AUTH_SOCK"); s != "" && !strings.HasPrefix(filepath.ToSlash(s), "//./pipe/") {
		_ = os.Unsetenv("SSH_AUTH_SOCK")
	}
}

// nativeSSH returns the folder that has to come first in dirs, or nothing if the first ssh
// there is fine or the only one. A newer ssh that somebody has installed goes before the one
// in the system folder.
func nativeSSH(dirs []string, system string) string {
	has := func(dir, file string) bool {
		info, err := os.Stat(filepath.Join(dir, file))
		return err == nil && !info.IsDir()
	}
	with := slices.DeleteFunc(append(slices.Clone(dirs), system), func(dir string) bool {
		return !filepath.IsAbs(dir) || !has(dir, "ssh.exe")
	})
	native := slices.IndexFunc(with, func(dir string) bool {
		return !has(dir, "msys-2.0.dll") && !has(dir, "cygwin1.dll")
	})
	if native < 0 || native == 0 && slices.Contains(dirs, with[0]) {
		return ""
	}
	return with[native]
}
