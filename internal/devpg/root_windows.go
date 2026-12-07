//go:build windows

package devpg

func isRoot() bool { return false }

// processAlive: di Windows pemeriksaan diserahkan ke pg_ctl (pesan errornya sudah jelas).
func processAlive(int) bool { return false }
