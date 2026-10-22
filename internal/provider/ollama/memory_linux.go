//go:build linux

package ollama

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func physicalMemoryBytes() (uint64, error) {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && fields[0] == "MemTotal:" {
			kibibytes, parseErr := strconv.ParseUint(fields[1], 10, 64)
			if parseErr != nil || kibibytes == 0 {
				return 0, fmt.Errorf("invalid_meminfo_memtotal")
			}
			return kibibytes * 1024, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, err
	}
	return 0, fmt.Errorf("meminfo_memtotal_missing")
}
