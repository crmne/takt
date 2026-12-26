package coord

import (
	"bytes"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// jobListeners are the TCP addresses the processes of job id listen on
// here, by the TAKT_JOB_ID each one inherits. false means Takt can't tell:
// no such process is there to read (yet).
func jobListeners(id string) ([]listener, bool) {
	envs, _ := filepath.Glob("/proc/[0-9]*/environ")
	mark := []byte("TAKT_JOB_ID=" + id)
	inodes := map[string]bool{}
	found := false
	for _, p := range envs {
		env, err := os.ReadFile(p)
		if err != nil || !hasVar(env, mark) {
			continue
		}
		found = true
		fds, _ := filepath.Glob(filepath.Join(filepath.Dir(p), "fd", "*"))
		for _, fd := range fds {
			if to, err := os.Readlink(fd); err == nil && strings.HasPrefix(to, "socket:[") {
				inodes[strings.TrimSuffix(strings.TrimPrefix(to, "socket:["), "]")] = true
			}
		}
	}
	var out []listener
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, _ := os.ReadFile(table)
		out = append(out, listenersIn(string(data), inodes)...)
	}
	return out, found
}

func hasVar(env, want []byte) bool {
	for _, v := range bytes.Split(env, []byte{0}) {
		if bytes.Equal(v, want) {
			return true
		}
	}
	return false
}

// listenersIn are the listening sockets of a /proc/net/tcp table whose
// inode is one of inodes.
func listenersIn(table string, inodes map[string]bool) []listener {
	const listening = "0A"
	var out []listener
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || f[3] != listening || !inodes[f[9]] {
			continue
		}
		addr, p, _ := strings.Cut(f[1], ":")
		port, err := strconv.ParseUint(p, 16, 16)
		ip := procIP(addr)
		if err != nil || ip == nil {
			continue
		}
		host := ip.String()
		switch {
		case ip.IsUnspecified(), ip.Equal(net.IPv6loopback):
			host = "localhost"
		case ip.To4() == nil:
			host = "[" + host + "]"
		}
		out = append(out, listener{host: host, port: int(port)})
	}
	return out
}

// procIP reads an address as /proc/net/tcp writes it: in hex, each four
// bytes in the machine's own order (little-endian on what Takt runs on).
func procIP(s string) net.IP {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 4 && len(b) != 16 {
		return nil
	}
	for i := 0; i < len(b); i += 4 {
		b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	return net.IP(b)
}
