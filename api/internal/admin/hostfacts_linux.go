//go:build linux

package admin

import (
	"os"
	"strings"
	"syscall"
)

// hostFacts reads the two INSTALL.md settings the API can see on Linux: an
// NTP-synchronized clock (§4.1 — TOTP codes and audit timestamps depend on
// it) and the SELinux mode (§7).
func hostFacts() HostFacts {
	var f HostFacts

	// A read-only adjtimex (no mode bits) needs no privilege and works for
	// chronyd and ntpd alike. The returned state is deliberately ignored:
	// it is TIME_ERROR whenever STA_UNSYNC is set, which chronyd keeps set
	// while synchronized unless rtcsync is configured.
	var tx syscall.Timex
	if _, err := syscall.Adjtimex(&tx); err == nil {
		synced := clockSynchronized(int64(tx.Maxerror))
		f.ClockSynchronized = &synced
	}

	mode := "disabled"
	if raw, err := os.ReadFile("/sys/fs/selinux/enforce"); err == nil {
		switch strings.TrimSpace(string(raw)) {
		case "1":
			mode = "enforcing"
		case "0":
			mode = "permissive"
		}
	} else if !os.IsNotExist(err) {
		return f // present but unreadable: unknown
	}
	f.SELinux = &mode
	return f
}
