package mcp

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Ports below minPort need privileges on most systems and the kernel
// never hands one out for port 0, so a file that names one is garbage.
const (
	minPort = 1024
	maxPort = 65535
)

// UserPortFile is the usual Options.PortFile for the app called name:
// gooey/mcp/<name>.port under the user's config directory
// ($XDG_CONFIG_HOME on Linux, the platform equivalent elsewhere). Give
// each app its own name, because apps that share a file compete for one
// port.
//
// It returns "", which remembers nothing, when there is no config
// directory: an app must not fail to start over that.
func UserPortFile(name string) string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "gooey", "mcp", name+".port")
}

// Listen is the listener Serve uses, for a host that mounts Handler on
// its own http.Server. addr is as in Options.Addr and portFile as in
// Options.PortFile.
//
// Only a port 0 in addr is ever replaced. The host is the caller's.
func Listen(addr, portFile string) (net.Listener, error) {
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	host, port, err := net.SplitHostPort(addr)
	if portFile == "" || err != nil || (port != "0" && port != "") {
		return net.Listen("tcp", addr)
	}
	if p, ok := readPort(portFile); ok {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(p)))
		if err == nil {
			return ln, nil
		}
		// Somebody has the port, most likely another instance of this
		// app. The file stays as it is: it is that instance's port, and
		// a client is registered against it.
		return net.Listen("tcp", addr)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	if a, ok := ln.Addr().(*net.TCPAddr); ok {
		// Written now rather than on Close, so a crash keeps the port.
		// The error is dropped: the server is up, and all that is lost
		// is the same port next time.
		_ = writePort(portFile, a.Port)
	}
	return ln, nil
}

// readPort reads the remembered port. A file that is missing, cannot be
// read or holds anything but a usable port is nothing remembered.
func readPort(path string) (int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	// Bounded, because the file can be anything; a port is five digits.
	b, err := io.ReadAll(io.LimitReader(f, 64))
	if err != nil {
		return 0, false
	}
	p, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || p < minPort || p > maxPort {
		return 0, false
	}
	return p, true
}

// writePort remembers port unless path already holds one. The file
// appears whole or not at all, readable and writable by its owner only.
func writePort(path string, port int) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(strconv.Itoa(port) + "\n")
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	// Link refuses an existing file, so of two instances that start
	// together with nothing remembered, one is remembered and the other
	// cannot replace it.
	if os.Link(tmp.Name(), path) == nil {
		return nil
	}
	// The file exists, or this filesystem has no hard links. Only a file
	// that holds no port may be replaced.
	if _, ok := readPort(path); ok {
		return nil
	}
	return os.Rename(tmp.Name(), path)
}
