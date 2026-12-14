package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const jobListAttribute = 0x0002000d // PROC_THREAD_ATTRIBUTE_JOB_LIST

type console struct {
	input, output *os.File
	process, job  windows.Handle
	pty           windows.Handle
	ptyInput      windows.Handle
	ptyOutput     windows.Handle
	pid           uint32
}

func shellCommand(shell, name string, explicit []string) ([]string, []string, error) {
	env := append(os.Environ(), "ZMX_SESSION="+name)
	if len(explicit) > 0 {
		return explicit, env, nil
	}
	executable, err := resolveShell(shell, windows.GetSystemDirectory, exec.LookPath)
	if err != nil {
		return nil, nil, err
	}
	switch strings.ToLower(filepath.Base(executable)) {
	case "cmd.exe":
		prompt := os.Getenv("PROMPT")
		if prompt == "" {
			prompt = "$P$G"
		}
		env = append(env, "PROMPT=["+strings.ReplaceAll(name, "$", "$$")+"]$S"+prompt)
		return []string{executable, "/K"}, env, nil
	default:
		script := `$global:__zmxOriginalPrompt = $function:prompt
function global:prompt {
    Write-Host -NoNewline ("[" + $env:ZMX_SESSION + "] ")
    & $global:__zmxOriginalPrompt
}
`
		data := utf16.Encode([]rune(script))
		encoded := make([]byte, 0, len(data)*2)
		for _, ch := range data {
			encoded = append(encoded, byte(ch), byte(ch>>8))
		}
		return []string{executable, "-NoLogo", "-NoExit", "-EncodedCommand", base64.StdEncoding.EncodeToString(encoded)}, env, nil
	}
}

func resolveShell(shell string, systemDirectory func() (string, error), lookup func(string) (string, error)) (string, error) {
	shell = strings.TrimSuffix(strings.ToLower(shell), ".exe")
	var candidates []string
	switch shell {
	case "":
		candidates = []string{"powershell", "pwsh", "cmd"}
	case "powershell", "pwsh", "cmd":
		candidates = []string{shell}
	default:
		return "", fmt.Errorf("unknown shell %q; choose cmd, powershell, or pwsh", shell)
	}
	system, _ := systemDirectory()
	for _, name := range candidates {
		file := name + ".exe"
		if system != "" && name != "pwsh" {
			path := filepath.Join(system, file)
			if name == "powershell" {
				path = filepath.Join(system, "WindowsPowerShell", "v1.0", file)
			}
			if path, err := lookup(path); err == nil {
				return path, nil
			}
		}
		if path, err := lookup(file); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("could not find %s on this computer", strings.Join(candidates, ", "))
}

func environmentBlock(env []string) []uint16 {
	entries := make(map[string]string)
	for _, entry := range env {
		// Windows may include drive entries such as =C:=C:\path.
		offset := 0
		if strings.HasPrefix(entry, "=") {
			offset = 1
		}
		if index := strings.IndexByte(entry[offset:], '='); index >= 0 {
			entries[strings.ToUpper(entry[:offset+index])] = entry
		}
	}
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var block strings.Builder
	for _, key := range keys {
		block.WriteString(entries[key])
		block.WriteByte(0)
	}
	block.WriteByte(0)
	return utf16.Encode([]rune(block.String()))
}

func startConsole(args, env []string, size windows.Coord) (*console, error) {
	if err := windows.NewLazySystemDLL("kernel32.dll").NewProc("CreatePseudoConsole").Find(); err != nil {
		return nil, fmt.Errorf("ConPTY requires Windows 10 build 17763 or later: %w", err)
	}
	executable, err := exec.LookPath(args[0])
	if err != nil {
		return nil, err
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return nil, err
	}
	app, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return nil, err
	}
	command, err := windows.UTF16FromString(windows.ComposeCommandLine(append([]string{executable}, args[1:]...)))
	if err != nil {
		return nil, err
	}

	var inputR, inputW, outputR, outputW windows.Handle
	if err := windows.CreatePipe(&inputR, &inputW, nil, 0); err != nil {
		return nil, err
	}
	input := os.NewFile(uintptr(inputW), "ConPTY input")
	success := false
	defer func() {
		if !success {
			input.Close()
			windows.CloseHandle(inputR)
		}
	}()
	if err := windows.CreatePipe(&outputR, &outputW, nil, 0); err != nil {
		return nil, err
	}
	output := os.NewFile(uintptr(outputR), "ConPTY output")
	defer func() {
		if !success {
			output.Close()
			windows.CloseHandle(outputW)
		}
	}()
	var pty windows.Handle
	if err := windows.CreatePseudoConsole(size, inputR, outputW, 0, &pty); err != nil {
		return nil, err
	}
	defer func() {
		if !success {
			output.Close()
			windows.ClosePseudoConsole(pty)
		}
	}()

	attrs, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	if err := setPseudoConsoleAttribute(attrs, pty); err != nil {
		return nil, err
	}
	info := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	info.Cb = uint32(unsafe.Sizeof(info))
	// Leave the standard handles null so Windows supplies the ConPTY
	// handles instead of inheriting the detached host's redirected handles.
	info.Flags = windows.STARTF_USESTDHANDLES

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !success {
			windows.CloseHandle(job)
		}
	}()
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, err
	}
	if err := attrs.Update(jobListAttribute, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return nil, err
	}

	var process windows.ProcessInformation
	block := environmentBlock(env)
	flags := uint32(windows.CREATE_UNICODE_ENVIRONMENT | windows.EXTENDED_STARTUPINFO_PRESENT)
	err = windows.CreateProcess(app, &command[0], nil, nil, false, flags,
		&block[0], nil, &info.StartupInfo, &process)
	runtime.KeepAlive(attrs)
	if err != nil {
		return nil, err
	}
	windows.CloseHandle(process.Thread)
	success = true
	return &console{
		input: input, output: output, process: process.Process, job: job,
		pty: pty, ptyInput: inputR, ptyOutput: outputW, pid: process.ProcessId,
	}, nil
}

func setPseudoConsoleAttribute(attrs *windows.ProcThreadAttributeListContainer, pty windows.Handle) error {
	// The attribute takes the opaque native pointer value, not its address.
	return attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE,
		*(*unsafe.Pointer)(unsafe.Pointer(&pty)), unsafe.Sizeof(pty))
}

func (c *console) wait() {
	event, err := windows.WaitForSingleObject(c.process, windows.INFINITE)
	var code uint32
	exitErr := windows.GetExitCodeProcess(c.process, &code)
	trace("console %d exited, event %d, code %08x, errors: %v / %v", c.pid, event, code, err, exitErr)
}

func (c *console) close(exited <-chan struct{}) {
	_ = windows.CloseHandle(c.job)
	<-exited
	c.input.Close()
	_ = windows.CloseHandle(c.ptyInput)
	_ = windows.CloseHandle(c.ptyOutput)
	// The output pump continues draining while ConPTY shuts down.
	windows.ClosePseudoConsole(c.pty)
	c.output.Close()
	_ = windows.CloseHandle(c.process)
}
