package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveDefaultShell(t *testing.T) {
	const system = `C:\Windows\System32`
	powershell := filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := filepath.Join(system, "cmd.exe")
	for _, test := range []struct {
		name      string
		available []string
		expected  string
	}{
		{"Windows PowerShell first", []string{cmd, "pwsh.exe", powershell}, powershell},
		{"PowerShell 7 available", []string{cmd, "pwsh.exe"}, "pwsh.exe"},
		{"CMD fallback", []string{cmd}, cmd},
	} {
		t.Run(test.name, func(t *testing.T) {
			path, err := resolveShell("", func() (string, error) { return system, nil }, func(name string) (string, error) {
				for _, available := range test.available {
					if name == available {
						return name, nil
					}
				}
				return "", os.ErrNotExist
			})
			if err != nil || path != test.expected {
				t.Fatalf("resolved %q, %v; want %q", path, err, test.expected)
			}
		})
	}
}
