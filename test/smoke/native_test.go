//go:build smoke

package smoke

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// nativeHost drives testdata/native_host.c over its line protocol.
type nativeHost struct {
	t     *testing.T
	cmd   *exec.Cmd
	in    io.WriteCloser
	lines chan string
	log   []string
}

func buildNativeHost(t *testing.T) (dir, driver string) {
	t.Helper()
	libName, driverName := "vst3go_native.so", "native_host"
	switch runtime.GOOS {
	case "linux":
	case "windows":
		libName, driverName = "vst3go_native.dll", "native_host.exe"
	default:
		t.Skipf("native editor smoke test not wired up for %s", runtime.GOOS)
	}
	cc := findCC(t)
	root, tmp := repoRoot(t), t.TempDir()
	lib := filepath.Join(tmp, libName)
	driver = filepath.Join(tmp, driverName)
	run(t, root, nil, "go", "build", "-buildvcs=false", "-buildmode=c-shared", "-o", lib, "./test/smoke/nativefixture")
	args := []string{"-Wall", "-Wextra", "-Werror", "-o", driver,
		filepath.Join(root, "test", "smoke", "testdata", "native_host.c"), lib, "-I" + filepath.Join(root, "include")}
	if runtime.GOOS != "windows" {
		args = append(args, "-Wl,-rpath,"+tmp)
	} else {
		args = append(args, "-lgdi32", "-luser32")
	}
	run(t, root, nil, cc, args...)
	return tmp, driver
}

func startNativeHost(t *testing.T, dir, driver string) *nativeHost {
	t.Helper()
	cmd := exec.Command(driver)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+dir)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	h := &nativeHost{t: t, cmd: cmd, in: in, lines: make(chan string, 256)}
	go func() {
		s := bufio.NewScanner(out)
		for s.Scan() {
			h.lines <- s.Text()
		}
		close(h.lines)
	}()
	t.Cleanup(func() {
		_ = in.Close()
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
		}
	})
	return h
}

// do sends one command and returns the lines printed before its "ok".
func (h *nativeHost) do(command string) []string {
	h.t.Helper()
	if _, err := io.WriteString(h.in, command+"\n"); err != nil {
		h.t.Fatalf("%s: %v (log %q)", command, err, h.log)
	}
	var lines []string
	timeout := time.After(10 * time.Second)
	for {
		select {
		case line, ok := <-h.lines:
			if !ok {
				h.t.Fatalf("%s: host exited (log %q)", command, h.log)
			}
			h.log = append(h.log, line)
			switch {
			case line == "ok":
				return lines
			case strings.HasPrefix(line, "fail"):
				h.t.Fatalf("%s: %s (log %q)", command, line, h.log)
			}
			lines = append(lines, line)
		case <-timeout:
			h.t.Fatalf("%s: timed out (log %q)", command, h.log)
		}
	}
}

func (h *nativeHost) quit() {
	h.t.Helper()
	_, _ = io.WriteString(h.in, "quit\n")
	for line := range h.lines {
		h.log = append(h.log, line)
		if line == "bye" {
			return
		}
	}
	h.t.Fatalf("host did not exit cleanly (log %q)", h.log)
}

func contains(lines []string, prefix string) bool {
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}
	return false
}
