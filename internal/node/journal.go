package node

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type JournalReport struct {
	ReaderAvailable bool           `json:"readerAvailable"`
	FilesFound      int            `json:"filesFound"`
	FilesSampled    int            `json:"filesSampled"`
	ReadFailures    int            `json:"readFailures"`
	BootsInSample   int            `json:"bootsInSample"`
	ServiceErrors   map[string]int `json:"serviceErrorsInSample"`
}

var machineID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func checkJournal(ctx context.Context, root *os.Root) JournalReport {
	const directory = "/var/log/journal"
	var current, rotated []string
	for _, machine := range listGuest(root, directory) {
		if !machineID.MatchString(machine.Name()) {
			continue
		}
		machineDir := path.Join(directory, machine.Name())
		for _, file := range listGuest(root, machineDir) {
			if file.Name() == "system.journal" {
				current = append(current, path.Join(machineDir, file.Name()))
			} else if strings.HasPrefix(file.Name(), "system@") && strings.HasSuffix(file.Name(), ".journal") {
				rotated = append(rotated, path.Join(machineDir, file.Name()))
			}
		}
	}
	report := JournalReport{FilesFound: len(current) + len(rotated), ServiceErrors: map[string]int{}}
	if _, err := exec.LookPath("journalctl"); err != nil {
		return report
	}
	report.ReaderAvailable = true
	boots := map[string]bool{}
	files := append(current, rotated...)
	for _, name := range files[:min(len(files), 6)] {
		data, err := sampleJournal(ctx, root, name)
		if err != nil {
			report.ReadFailures++
			continue
		}
		report.FilesSampled++
		countJournal(data, boots, report.ServiceErrors)
	}
	report.BootsInSample = len(boots)
	return report
}

func sampleJournal(ctx context.Context, root *os.Root, name string) ([]byte, error) {
	file, err := openRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// Pass the open guest file, so journalctl never resolves a guest path.
	command := exec.CommandContext(ctx, "journalctl", "--file=/proc/self/fd/3", "--lines=150",
		"--no-pager", "--quiet", "--output=json", "--output-fields=_BOOT_ID,_SYSTEMD_UNIT,UNIT,PRIORITY")
	command.ExtraFiles = []*os.File{file}
	return command.Output()
}

func countJournal(data []byte, boots map[string]bool, serviceErrors map[string]int) {
	for line := range strings.Lines(string(data)) {
		var event struct {
			Boot         string `json:"_BOOT_ID"`
			ProcessUnit  string `json:"_SYSTEMD_UNIT"`
			AffectedUnit string `json:"UNIT"`
			Priority     string `json:"PRIORITY"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if machineID.MatchString(event.Boot) {
			boots[event.Boot] = true
		}
		priority, err := strconv.Atoi(event.Priority)
		if err != nil || priority < 0 || priority > 3 {
			continue
		}
		unit := event.AffectedUnit
		if unit == "" {
			unit = event.ProcessUnit
		}
		switch unit {
		case "sshd.service", "NetworkManager.service", "wpa_supplicant.service", "iwd.service", "firewall.service", "nftables.service", "k3s.service":
			serviceErrors[unit]++
		}
	}
}
