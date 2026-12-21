package monagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// The windows.* keys. Most come from the Windows API directly; the event
// log, performance counters and listening ports use a fixed PowerShell
// command with the parameters in environment variables, never in the
// command itself.

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGetSystemTimes       = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetTickCount64       = kernel32.NewProc("GetTickCount64")
)

func readNative(ctx context.Context, name string, params []string) (string, error) {
	switch name {
	case "windows.cpu.util":
		return cpuUtil(ctx)
	case "windows.cpu.num":
		return strconv.Itoa(runtime.NumCPU()), nil
	case "windows.memory":
		return memory(param(params, 0, "pused"))
	case "windows.uptime":
		r, _, _ := procGetTickCount64.Call()
		return strconv.FormatUint(uint64(r)/1000, 10), nil
	case "windows.os":
		return systemName(), nil
	case "windows.fs.discovery":
		return fsDiscovery()
	case "windows.fs.size":
		return fsSize(param(params, 0, ""), param(params, 1, "pused"))
	case "windows.service.discovery":
		return serviceDiscovery()
	case "windows.service.state":
		return serviceState(param(params, 0, ""))
	case "windows.process.count":
		return processCount(param(params, 0, ""))
	case "windows.eventlog.count":
		return eventLogCount(ctx, param(params, 0, "System"), param(params, 1, "error"), param(params, 2, "15"))
	case "windows.perf":
		return perfCounter(ctx, param(params, 0, ""))
	case "windows.net.listen":
		return listening(ctx, param(params, 0, ""))
	}
	return "", ErrUnsupported
}

// --- CPU and memory -------------------------------------------------------------------

type cpuSample struct {
	at                 time.Time
	idle, kernel, user uint64
}

var (
	cpuMu   sync.Mutex
	cpuLast cpuSample
)

func ft(f windows.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }

func sampleCPU() (cpuSample, error) {
	var idle, kernel, user windows.Filetime
	r, _, e := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	if r == 0 {
		return cpuSample{}, e
	}
	return cpuSample{at: time.Now(), idle: ft(idle), kernel: ft(kernel), user: ft(user)}, nil
}

// cpuUtil is the CPU use since the previous reading; the first time, or
// after a long pause, it measures over one second.
func cpuUtil(ctx context.Context) (string, error) {
	cpuMu.Lock()
	defer cpuMu.Unlock()
	prev := cpuLast
	if prev.at.IsZero() || time.Since(prev.at) > 10*time.Minute {
		var err error
		if prev, err = sampleCPU(); err != nil {
			return "", err
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	cur, err := sampleCPU()
	if err != nil {
		return "", err
	}
	cpuLast = cur
	total := (cur.kernel - prev.kernel) + (cur.user - prev.user) // kernel time includes idle time
	if total == 0 {
		return "0", nil
	}
	busy := float64(total-(cur.idle-prev.idle)) / float64(total) * 100
	return strconv.FormatFloat(max(min(busy, 100), 0), 'f', 2, 64), nil
}

type memoryStatusEx struct {
	length               uint32
	memoryLoad           uint32
	totalPhys            uint64
	availPhys            uint64
	totalPageFile        uint64
	availPageFile        uint64
	totalVirtual         uint64
	availVirtual         uint64
	availExtendedVirtual uint64
}

func memory(mode string) (string, error) {
	var m memoryStatusEx
	m.length = uint32(unsafe.Sizeof(m))
	r, _, e := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m)))
	if r == 0 {
		return "", e
	}
	switch mode {
	case "total":
		return strconv.FormatUint(m.totalPhys, 10), nil
	case "available", "free":
		return strconv.FormatUint(m.availPhys, 10), nil
	case "used":
		return strconv.FormatUint(m.totalPhys-m.availPhys, 10), nil
	case "pused", "pavailable":
		if m.totalPhys == 0 {
			return "0", nil
		}
		used := float64(m.totalPhys-m.availPhys) / float64(m.totalPhys) * 100
		if mode == "pavailable" {
			used = 100 - used
		}
		return strconv.FormatFloat(used, 'f', 2, 64), nil
	}
	return "", fmt.Errorf("windows.memory: mode is total, available, used, pused or pavailable, not %q", mode)
}

// systemName is the edition and build, such as "Windows 11 Pro 23H2
// (build 22631)".
func systemName() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer func() { _ = k.Close() }()
	product, _, _ := k.GetStringValue("ProductName")
	display, _, _ := k.GetStringValue("DisplayVersion")
	build, _, _ := k.GetStringValue("CurrentBuild")
	// Windows 11 still says Windows 10 in ProductName.
	if n, _ := strconv.Atoi(build); n >= 22000 {
		product = strings.Replace(product, "Windows 10", "Windows 11", 1)
	}
	out := strings.TrimSpace(product + " " + display)
	if build != "" {
		out += " (build " + build + ")"
	}
	return out
}

// --- disks --------------------------------------------------------------------------------

func lldJSON(rows []map[string]string) (string, error) {
	if rows == nil {
		rows = []map[string]string{}
	}
	raw, err := json.Marshal(rows)
	return string(raw), err
}

func fsDiscovery() (string, error) {
	buf := make([]uint16, 512)
	n, err := windows.GetLogicalDriveStrings(uint32(len(buf)), &buf[0])
	if err != nil {
		return "", err
	}
	var rows []map[string]string
	for _, root := range strings.Split(windows.UTF16ToString(buf[:n]), "\x00") {
		if root == "" {
			continue
		}
		p, _ := windows.UTF16PtrFromString(root)
		if windows.GetDriveType(p) != windows.DRIVE_FIXED {
			continue
		}
		label := make([]uint16, 261)
		fs := make([]uint16, 261)
		_ = windows.GetVolumeInformation(p, &label[0], uint32(len(label)), nil, nil, nil, &fs[0], uint32(len(fs)))
		rows = append(rows, map[string]string{
			"{#FSNAME}":  strings.TrimSuffix(root, `\`),
			"{#FSLABEL}": windows.UTF16ToString(label),
			"{#FSTYPE}":  windows.UTF16ToString(fs),
		})
	}
	return lldJSON(rows)
}

var driveRE = regexp.MustCompile(`^[A-Za-z]:\\?$`)

func fsSize(drive, mode string) (string, error) {
	if !driveRE.MatchString(drive) {
		return "", errors.New("windows.fs.size: give a drive letter, such as C:")
	}
	root := strings.TrimSuffix(drive, `\`) + `\`
	p, _ := windows.UTF16PtrFromString(root)
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &total, &free); err != nil {
		return "", err
	}
	switch mode {
	case "total":
		return strconv.FormatUint(total, 10), nil
	case "free":
		return strconv.FormatUint(free, 10), nil
	case "used":
		return strconv.FormatUint(total-free, 10), nil
	case "pused", "pfree":
		if total == 0 {
			return "0", nil
		}
		v := float64(total-free) / float64(total) * 100
		if mode == "pfree" {
			v = 100 - v
		}
		return strconv.FormatFloat(v, 'f', 2, 64), nil
	}
	return "", fmt.Errorf("windows.fs.size: mode is total, free, used, pused or pfree, not %q", mode)
}

// --- services -------------------------------------------------------------------------

func openSCM() (*mgr.Mgr, error) {
	h, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT|windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return nil, err
	}
	return &mgr.Mgr{Handle: h}, nil
}

func openService(m *mgr.Mgr, name string) (*mgr.Service, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.OpenService(m.Handle, p, windows.SERVICE_QUERY_CONFIG|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return nil, err
	}
	return &mgr.Service{Name: name, Handle: h}, nil
}

// startInfo gives the start type and display name of a service, and
// whether it starts on a trigger (such services are often stopped on
// purpose).
func startInfo(s *mgr.Service) (start uint32, display string, trigger bool, err error) {
	n := uint32(1024)
	var cfg *windows.QUERY_SERVICE_CONFIG
	for {
		b := make([]byte, n)
		cfg = (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&b[0]))
		err = windows.QueryServiceConfig(s.Handle, cfg, n, &n)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.ERROR_INSUFFICIENT_BUFFER) || n <= uint32(len(b)) {
			return 0, "", false, err
		}
	}
	start, display = cfg.StartType, windows.UTF16PtrToString(cfg.DisplayName)
	var need uint32
	b := make([]byte, 256)
	for {
		err := windows.QueryServiceConfig2(s.Handle, windows.SERVICE_CONFIG_TRIGGER_INFO, &b[0], uint32(len(b)), &need)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.ERROR_INSUFFICIENT_BUFFER) || need <= uint32(len(b)) {
			return start, display, false, nil
		}
		b = make([]byte, need)
	}
	// SERVICE_TRIGGER_INFO starts with the number of triggers.
	trigger = *(*uint32)(unsafe.Pointer(&b[0])) > 0
	return start, display, trigger, nil
}

func serviceDiscovery() (string, error) {
	m, err := openSCM()
	if err != nil {
		return "", err
	}
	defer func() { _ = m.Disconnect() }()
	names, err := m.ListServices()
	if err != nil {
		return "", err
	}
	sort.Strings(names)
	var rows []map[string]string
	for _, name := range names {
		s, err := openService(m, name)
		if err != nil {
			continue
		}
		start, display, trigger, err := startInfo(s)
		_ = s.Close()
		if err != nil || start != windows.SERVICE_AUTO_START || trigger {
			continue
		}
		rows = append(rows, map[string]string{"{#SERVICE}": name, "{#DISPLAYNAME}": display})
	}
	return lldJSON(rows)
}

func serviceState(name string) (string, error) {
	if name == "" {
		return "", errors.New("windows.service.state: give the name of the service")
	}
	m, err := openSCM()
	if err != nil {
		return "", err
	}
	defer func() { _ = m.Disconnect() }()
	s, err := openService(m, name)
	if err != nil {
		return "", fmt.Errorf("service %s: %w", name, err)
	}
	defer func() { _ = s.Close() }()
	st, err := s.Query()
	if err != nil {
		return "", err
	}
	if st.State == svc.Running {
		return "1", nil
	}
	return "0", nil
}

// --- processes ------------------------------------------------------------------------

func processCount(name string) (string, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = windows.CloseHandle(snap) }()
	want := strings.ToLower(strings.TrimSuffix(strings.ToLower(name), ".exe"))
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	n := 0
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		exe := strings.TrimSuffix(strings.ToLower(windows.UTF16ToString(e.ExeFile[:])), ".exe")
		if want == "" || exe == want {
			n++
		}
	}
	return strconv.Itoa(n), nil
}

// --- through PowerShell ---------------------------------------------------------------

var (
	logNameRE = regexp.MustCompile(`^[A-Za-z0-9 ._/-]{1,128}$`)
	counterRE = regexp.MustCompile(`^\\[^\x00-\x1f]{1,255}$`)
	levels    = map[string]string{"critical": "1", "error": "1,2", "warning": "1,2,3"}
)

// powershell runs a fixed command with the parameters in the environment.
func powershell(ctx context.Context, command string, env ...string) (string, error) {
	p, err := exec.LookPath("powershell.exe")
	if err != nil {
		return "", errors.New("powershell.exe not found")
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, p, "-NoProfile", "-NonInteractive", "-Command", "$ProgressPreference='SilentlyContinue';"+command)
	cmd.Env = append(os.Environ(), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	var out, errOut limited
	out.max, errOut.max = outputMax, 4<<10
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if msg := shortLine(errOut.String()); msg != "" {
			return "", errors.New(msg)
		}
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func eventLogCount(ctx context.Context, log, level, minutes string) (string, error) {
	if !logNameRE.MatchString(log) {
		return "", errors.New("windows.eventlog.count: give the name of a log, such as System or Application")
	}
	lv, ok := levels[strings.ToLower(level)]
	if !ok {
		return "", errors.New("windows.eventlog.count: level is critical, error or warning")
	}
	m, err := strconv.Atoi(minutes)
	if err != nil || m < 1 || m > 10080 {
		return "", errors.New("windows.eventlog.count: minutes between 1 and 10080")
	}
	return powershell(ctx, `$l=[int[]]($env:CF_LEVELS -split ',');`+
		`@(Get-WinEvent -FilterHashtable @{LogName=$env:CF_LOG;Level=$l;StartTime=(Get-Date).AddMinutes(-[int]$env:CF_MINUTES)} -ErrorAction SilentlyContinue).Count`,
		"CF_LOG="+log, "CF_LEVELS="+lv, "CF_MINUTES="+strconv.Itoa(m))
}

func perfCounter(ctx context.Context, counter string) (string, error) {
	if !counterRE.MatchString(counter) {
		return "", errors.New(`windows.perf: give a counter path, such as \Processor(_Total)\% Processor Time`)
	}
	v, err := powershell(ctx, `$c=(Get-Counter -Counter $env:CF_COUNTER -SampleInterval 1 -MaxSamples 1 -ErrorAction Stop).CounterSamples[0].CookedValue;`+
		`[string]::Format([Globalization.CultureInfo]::InvariantCulture,'{0}',$c)`, "CF_COUNTER="+counter)
	return v, err
}

func listening(ctx context.Context, port string) (string, error) {
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", errors.New("windows.net.listen: give a port between 1 and 65535")
	}
	return powershell(ctx, `if(Get-NetTCPConnection -State Listen -LocalPort ([int]$env:CF_PORT) -ErrorAction SilentlyContinue){1}else{0}`,
		"CF_PORT="+strconv.Itoa(n))
}
