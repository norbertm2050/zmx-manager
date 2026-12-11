package main

import (
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

//go:embed shell/prompt.bash shell/bashrc shell/prompt.fish shell/zsh/*
var promptFiles embed.FS

func (i installation) installPrompts() error {
	for _, name := range []string{"shell", "shell/zsh"} {
		if err := makeInstallDir(i.path(name)); err != nil {
			return err
		}
	}
	for _, name := range []string{
		"shell/prompt.bash", "shell/bashrc", "shell/prompt.fish",
		"shell/zsh/.zshenv", "shell/zsh/.zprofile", "shell/zsh/.zshrc", "shell/zsh/.zlogin",
	} {
		file, err := promptFiles.Open(name)
		if err != nil {
			return err
		}
		err = writeFile(i.path(name), file, 0644)
		file.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (i installation) promptShell(args []string) ([]string, []string, error) {
	if os.Getenv("ZMX_MANAGER_PROMPT") == "0" {
		return args, nil, nil
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		return args, nil, nil
	}
	scripts := i.path("shell")
	switch filepath.Base(shell) {
	case "bash":
		rc := filepath.Join(scripts, "bashrc")
		if _, err := os.Stat(rc); err != nil {
			return args, nil, promptMissing(err)
		}
		return append(args, shell, "--rcfile", rc, "-i"), nil, nil
	case "zsh":
		zsh := filepath.Join(scripts, "zsh")
		if _, err := os.Stat(zsh); err != nil {
			return args, nil, promptMissing(err)
		}
		return args, []string{
			"ZMX_MANAGER_ZDOTDIR=" + os.Getenv("ZDOTDIR"),
			"ZDOTDIR=" + zsh,
		}, nil
	case "fish":
		path := filepath.Join(scripts, "prompt.fish")
		if _, err := os.Stat(path); err != nil {
			return args, nil, promptMissing(err)
		}
		quoted := strings.NewReplacer("\\", "\\\\", "'", "\\'").Replace(path)
		return append(args, shell, "--login", "--interactive", "--init-command", "source '"+quoted+"'"), nil, nil
	}
	return args, nil, nil
}

func promptMissing(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("prompt files are missing; run the installer again: %w", err)
	}
	return err
}
