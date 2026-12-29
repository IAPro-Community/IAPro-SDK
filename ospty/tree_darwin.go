//go:build darwin

// SPDX-License-Identifier: MIT
package ospty

import "golang.org/x/sys/unix"

// Include both orphaned jobs in the terminal session and descendants which
// have created new process groups. The host never supplies a process list.
func relatedProcesses(leader int) []int {
	table, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil
	}
	parents := make(map[int]int, len(table))
	ids := make(map[int]bool)
	for _, row := range table {
		id := int(row.Proc.P_pid)
		if id <= 1 || id == leader {
			continue
		}
		parents[id] = int(row.Eproc.Ppid)
		if session, err := unix.Getsid(id); err == nil && session == leader {
			ids[id] = true
		}
	}
	for _, id := range descendantPIDs(leader, parents) {
		ids[id] = true
	}
	result := make([]int, 0, len(ids))
	for id := range ids {
		result = append(result, id)
	}
	return result
}
