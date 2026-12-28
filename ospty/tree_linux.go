//go:build linux

// SPDX-License-Identifier: MIT
// Adapted from IAPro Calango internal/pty/tree_linux.go; see NOTICE.

package ospty

import (
	"bytes"
	"os"
	"strconv"
)

// relatedProcesses lists the processes in leader's session plus its descendants,
// read from /proc. The session survives the leader's exit, so this also finds
// background jobs a shell left behind in their own process group.
func relatedProcesses(leader int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	parent := map[int]int{}
	var out []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == leader {
			continue
		}
		ppid, sid, ok := readProcStat(pid)
		if !ok {
			continue
		}
		parent[pid] = ppid
		if sid == leader {
			out = append(out, pid)
		}
	}
	return append(out, descendantPIDs(leader, parent)...)
}

func readProcStat(pid int) (ppid, sid int, ok bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, 0, false
	}
	i := bytes.LastIndexByte(data, ')')
	if i < 0 {
		return 0, 0, false
	}
	fields := bytes.Fields(data[i+1:])
	if len(fields) < 4 {
		return 0, 0, false
	}
	ppid, err1 := strconv.Atoi(string(fields[1]))
	sid, err2 := strconv.Atoi(string(fields[3]))
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return ppid, sid, true
}

func descendantPIDs(root int, parent map[int]int) []int {
	children := map[int][]int{}
	for pid, ppid := range parent {
		children[ppid] = append(children[ppid], pid)
	}
	var out []int
	queue := []int{root}
	seen := map[int]bool{root: true}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		for _, c := range children[next] {
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
				queue = append(queue, c)
			}
		}
	}
	return out
}
