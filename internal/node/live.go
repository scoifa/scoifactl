package node

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type DoctorReport struct {
	HostArchitecture string `json:"hostArchitecture"`
	TargetSystem     string `json:"targetSystem"`
	NativeBuild      bool   `json:"nativeBuild"`
	CanEvaluate      bool   `json:"canEvaluate"`
	SSHClient        bool   `json:"sshClient"`
	JournalReader    bool   `json:"journalReader"`
}

func Doctor(ctx context.Context, arch string) (DoctorReport, error) {
	target, _, err := targetPlatform(arch)
	if err != nil {
		return DoctorReport{}, err
	}
	_, ssh := exec.LookPath("ssh")
	_, journal := exec.LookPath("journalctl")
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	nix := exec.CommandContext(ctx, "nix", "eval", "--extra-experimental-features", "nix-command flakes", "--raw", "--expr", `"ready"`)
	return DoctorReport{
		HostArchitecture: runtime.GOARCH, TargetSystem: target, NativeBuild: arch == runtime.GOARCH,
		CanEvaluate: nix.Run() == nil, SSHClient: ssh == nil, JournalReader: journal == nil,
	}, nil
}

type LiveReport struct {
	Hostname             string            `json:"hostname"`
	Architecture         string            `json:"architecture"`
	OS                   string            `json:"os"`
	LogicalCPUs          int               `json:"logicalCPUs"`
	MemoryTotalBytes     uint64            `json:"memoryTotalBytes"`
	MemoryAvailableBytes uint64            `json:"memoryAvailableBytes"`
	DiskTotalBytes       uint64            `json:"diskTotalBytes"`
	DiskUsedBytes        uint64            `json:"diskUsedBytes"`
	DiskAvailableBytes   uint64            `json:"diskAvailableBytes"`
	UptimeSeconds        uint64            `json:"uptimeSeconds"`
	SystemGeneration     string            `json:"systemGeneration"`
	Services             map[string]string `json:"services"`
}

func InspectLive(ctx context.Context) (LiveReport, error) {
	hostname, err := os.Hostname()
	if err != nil {
		return LiveReport{}, err
	}
	osRelease, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return LiveReport{}, err
	}
	memory, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return LiveReport{}, err
	}
	total, err := procUint(string(memory), "MemTotal:")
	if err != nil {
		return LiveReport{}, err
	}
	available, err := procUint(string(memory), "MemAvailable:")
	if err != nil {
		return LiveReport{}, err
	}
	uptime, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return LiveReport{}, err
	}
	seconds, err := procUint(string(uptime), "")
	if err != nil {
		return LiveReport{}, err
	}
	var disk syscall.Statfs_t
	if err := syscall.Statfs("/", &disk); err != nil {
		return LiveReport{}, err
	}
	report := LiveReport{
		Hostname: hostname, Architecture: runtime.GOARCH,
		OS: osLabel(string(osRelease)), LogicalCPUs: runtime.NumCPU(),
		MemoryTotalBytes: total * 1024, MemoryAvailableBytes: available * 1024,
		DiskTotalBytes: disk.Blocks * uint64(disk.Bsize), DiskAvailableBytes: disk.Bavail * uint64(disk.Bsize),
		DiskUsedBytes: (disk.Blocks - disk.Bfree) * uint64(disk.Bsize),
		UptimeSeconds: seconds, SystemGeneration: "unavailable", Services: make(map[string]string),
	}
	if generation, err := os.Readlink("/run/current-system"); err == nil {
		report.SystemGeneration = filepath.Base(generation)
	}
	for _, name := range []string{"sshd.service", "NetworkManager.service", "k3s.service", "firewall.service"} {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		result, _ := exec.CommandContext(ctx, "systemctl", "is-active", name).Output()
		cancel()
		switch state := strings.TrimSpace(string(result)); state {
		case "active", "inactive", "failed", "activating", "deactivating", "reloading", "maintenance":
			report.Services[name] = state
		default:
			report.Services[name] = "unavailable"
		}
	}
	return report, nil
}

func procUint(input, key string) (uint64, error) {
	for line := range strings.Lines(input) {
		if value, found := strings.CutPrefix(line, key); found {
			fields := strings.Fields(value)
			if len(fields) == 0 {
				break
			}
			integer, _, _ := strings.Cut(fields[0], ".")
			return strconv.ParseUint(integer, 10, 64)
		}
	}
	return 0, fmt.Errorf("missing kernel information for %q", key)
}

func osLabel(input string) string {
	for line := range strings.Lines(input) {
		if label, ok := strings.CutPrefix(strings.TrimSpace(line), "PRETTY_NAME="); ok {
			return strings.Trim(label, `"'`)
		}
	}
	return "unknown"
}

func targetPlatform(arch string) (system, module string, err error) {
	switch arch {
	case "amd64":
		return "x86_64-linux", "generic-x86_64", nil
	case "arm64":
		return "aarch64-linux", "raspberry-pi-4", nil
	default:
		return "", "", errors.New("--arch must be amd64 or arm64")
	}
}
