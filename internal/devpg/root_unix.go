//go:build !windows

package devpg

import "os"

func isRoot() bool { return os.Geteuid() == 0 }
