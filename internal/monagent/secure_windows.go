package monagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The directory with the key lives under %ProgramData%, where every user may
// create directories. So it is created with a fixed owner and fixed rights,
// and a directory or file that belongs to anyone else than Windows, the
// administrators or the service itself is refused: its owner could always
// give themselves access again.

const serviceAccount = `NT SERVICE\` + ServiceName

const (
	sidSystem           = "S-1-5-18"
	sidAdministrators   = "S-1-5-32-544"
	sidTrustedInstaller = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
	sidEventLogReaders  = "S-1-5-32-573"
	sidPerfMonitorUsers = "S-1-5-32-558"
)

// dirSDDL gives full rights to SYSTEM and administrators and lets the
// service read its configuration and write its log; nothing is inherited.
func dirSDDL() string {
	return "O:BAG:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;" + serviceSID(ServiceName) + ")"
}

// parentSDDL is for %ProgramData%\ClusterForge: others may look, not write.
const parentSDDL = "O:BAG:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;BU)"

// secureDir makes dir (and, in the default place, the ClusterForge directory
// above it) with fixed rights, or puts those rights on a directory that is
// already there and has a trusted owner.
func secureDir(dir string) error {
	if strings.EqualFold(filepath.Clean(dir), filepath.Clean(defaultDir())) {
		if err := secureOne(filepath.Dir(dir), parentSDDL); err != nil {
			return err
		}
	} else if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	if err := secureOne(dir, dirSDDL()); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := withHandle(filepath.Join(dir, e.Name()), windows.READ_CONTROL, func(windows.Handle) error { return nil }); err != nil {
			return err
		}
	}
	return nil
}

func secureOne(dir, sddl string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	err = windows.CreateDirectory(p, &sa)
	if err == nil {
		return nil
	}
	if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return withHandle(dir, windows.READ_CONTROL|windows.WRITE_DAC, func(h windows.Handle) error {
		if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT,
			windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
			return fmt.Errorf("protecting %s: %w", dir, err)
		}
		return nil
	})
}

// withHandle opens path itself (not what a link points to), refuses links
// and untrusted owners, and calls fn with the handle that was checked.
func withHandle(path string, access uint32, fn func(windows.Handle) error) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, access|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fmt.Errorf("opening %s: %w", path, err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("%s is a link; remove it and install again", path)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 && info.NumberOfLinks > 1 {
		return fmt.Errorf("%s has more than one name (hard link); remove it and install again", path)
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	switch owner.String() {
	case sidSystem, sidAdministrators, sidTrustedInstaller, serviceSID(ServiceName):
		return fn(h)
	}
	who := owner.String()
	if a, d, _, err := owner.LookupAccount(""); err == nil {
		who = d + `\` + a
	}
	return fmt.Errorf("%s belongs to %s, not to the administrators; look at what is in it, remove it and install again", path, who)
}

var (
	netapi32                    = windows.NewLazySystemDLL("netapi32.dll")
	procNetLocalGroupAddMembers = netapi32.NewProc("NetLocalGroupAddMembers")
	procNetLocalGroupDelMembers = netapi32.NewProc("NetLocalGroupDelMembers")
)

// joinReaders lets the account of the service read the event logs and the
// performance counters.
func joinReaders() error {
	return errors.Join(
		localGroup(procNetLocalGroupAddMembers, sidEventLogReaders, windows.ERROR_MEMBER_IN_ALIAS),
		localGroup(procNetLocalGroupAddMembers, sidPerfMonitorUsers, windows.ERROR_MEMBER_IN_ALIAS))
}

func leaveReaders() {
	_ = localGroup(procNetLocalGroupDelMembers, sidEventLogReaders, 0)
	_ = localGroup(procNetLocalGroupDelMembers, sidPerfMonitorUsers, 0)
}

// localGroup adds or removes the account of the service; the name of the
// group follows the language of Windows, so it is looked up.
func localGroup(proc *windows.LazyProc, group string, ignore syscall.Errno) error {
	gsid, err := windows.StringToSid(group)
	if err != nil {
		return err
	}
	name, _, _, err := gsid.LookupAccount("")
	if err != nil {
		return err
	}
	msid, err := windows.StringToSid(serviceSID(ServiceName))
	if err != nil {
		return err
	}
	np, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	member := struct{ sid *windows.SID }{msid}
	r, _, _ := proc.Call(0, uintptr(unsafe.Pointer(np)), 0, uintptr(unsafe.Pointer(&member)), 1)
	if r != 0 && syscall.Errno(r) != ignore {
		return fmt.Errorf("group %s: %w", name, syscall.Errno(r))
	}
	return nil
}
