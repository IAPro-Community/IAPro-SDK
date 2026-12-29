//go:build !windows && !linux && !darwin

// SPDX-License-Identifier: MIT

package ospty

// relatedProcesses has no stdlib-only process table reader on this platform;
// KillTree falls back to killing the process group leader and its process group.
func relatedProcesses(int) []int { return nil }
