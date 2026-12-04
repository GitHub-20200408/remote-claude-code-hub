//go:build linux

package terminal

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func ReadResourceUsage(pids []int) (ResourceUsage, error) {
	seen := make(map[int]struct{}, len(pids))
	usage := ResourceUsage{}
	for _, pid := range pids {
		if pid <= 0 {
			continue
		}
		if _, ok := seen[pid]; ok {
			continue
		}
		seen[pid] = struct{}{}
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/statm", pid))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return ResourceUsage{}, err
		}
		var size, resident int64
		if _, err := fmt.Sscanf(string(data), "%d %d", &size, &resident); err != nil {
			return ResourceUsage{}, fmt.Errorf("parse process %d statm: %w", pid, err)
		}
		usage.ProcessCount++
		usage.RSSKB += resident * int64(os.Getpagesize()) / 1024

		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return ResourceUsage{}, err
		}
		statLine := string(stat)
		commandEnd := strings.LastIndex(statLine, ")")
		if commandEnd < 0 {
			return ResourceUsage{}, fmt.Errorf("parse process %d stat: missing command delimiter", pid)
		}
		fields := strings.Fields(statLine[commandEnd+1:])
		if len(fields) < 13 {
			return ResourceUsage{}, fmt.Errorf("parse process %d stat: insufficient fields", pid)
		}
		userTicks, err := strconv.ParseInt(fields[11], 10, 64)
		if err != nil {
			return ResourceUsage{}, fmt.Errorf("parse process %d user CPU: %w", pid, err)
		}
		systemTicks, err := strconv.ParseInt(fields[12], 10, 64)
		if err != nil {
			return ResourceUsage{}, fmt.Errorf("parse process %d system CPU: %w", pid, err)
		}
		usage.CPUTicks += userTicks + systemTicks
	}
	return usage, nil
}
