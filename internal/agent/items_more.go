package agent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// More native keys that the Linux template of Zabbix
// reads: interrupts and context switches, logged-in users, installed
// packages and file checksums.

func init() {
	nativeItems["system.cpu.intr"] = itemProcStat("intr")
	nativeItems["system.cpu.switches"] = itemProcStat("ctxt")
	nativeItems["system.users.num"] = itemUsersNum
	nativeItems["system.sw.packages.get"] = itemPackagesGet
	nativeItems["cf.packages.installed"] = itemPackagesInstalled
	nativeItems["vfs.file.cksum"] = itemFileCksum
}

// itemProcStat reads a counter line of /proc/stat; the first number after
// the name is the total.
func itemProcStat(field string) nativeItem {
	return func(_ context.Context, r *itemReader, _ []string) (string, error) {
		f, err := os.Open(r.path("/proc/stat"))
		if err != nil {
			return "", err
		}
		defer func() { _ = f.Close() }()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			parts := strings.Fields(sc.Text())
			if len(parts) >= 2 && parts[0] == field {
				return parts[1], nil
			}
		}
		if err := sc.Err(); err != nil {
			return "", err
		}
		return "", fmt.Errorf("%s ontbreekt in /proc/stat", field)
	}
}

// utmp records on Linux (glibc, 64-bit time): 384 bytes, type first.
const (
	utmpSize        = 384
	utmpUserProcess = 7
)

// itemUsersNum counts the logged-in sessions in utmp, as who does.
func itemUsersNum(_ context.Context, r *itemReader, _ []string) (string, error) {
	b, err := os.ReadFile(r.path("/var/run/utmp"))
	if errors.Is(err, os.ErrNotExist) {
		b, err = os.ReadFile(r.path("/run/utmp"))
	}
	if errors.Is(err, os.ErrNotExist) {
		return "0", nil
	}
	if err != nil {
		return "", err
	}
	n := 0
	for off := 0; off+utmpSize <= len(b); off += utmpSize {
		if binary.LittleEndian.Uint32(b[off:off+4]) == utmpUserProcess {
			n++
		}
	}
	return strconv.Itoa(n), nil
}

// pkg is one entry of system.sw.packages.get, in the agent 2 format.
type pkg struct {
	Name        string `json:"name"`
	Manager     string `json:"manager"`
	Version     string `json:"version"`
	Size        int64  `json:"size"`
	Arch        string `json:"arch"`
	Buildtime   pkgTS  `json:"buildtime"`
	Installtime pkgTS  `json:"installtime"`
}

type pkgTS struct {
	Timestamp int64  `json:"timestamp"`
	Value     string `json:"value"`
}

// itemPackagesGet lists the installed dpkg packages as JSON. The template
// keeps a hash of it to report package changes. Parameters: a regular
// expression on the name and a manager (only dpkg is read).
func itemPackagesGet(_ context.Context, r *itemReader, p []string) (string, error) {
	if m := param(p, 1); m != "" && m != "all" && m != "dpkg" {
		return "[]", nil
	}
	var re *regexp.Regexp
	if expr := param(p, 0); expr != "" && expr != "all" {
		var err error
		if re, err = regexp.Compile(expr); err != nil {
			return "", err
		}
	}
	out := []pkg{}
	err := dpkgInstalled(r, func(x pkg) {
		if re == nil || re.MatchString(x.Name) {
			out = append(out, x)
		}
	})
	if errors.Is(err, os.ErrNotExist) {
		return "[]", nil
	}
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// itemPackagesInstalled counts the installed dpkg packages:
// cf.packages.installed. A rule on it says when software was added to the
// node or removed from it. The list itself is system.sw.packages.get,
// which is a large document to ask every hour only to count it. On a node
// without dpkg the item does not apply.
func itemPackagesInstalled(_ context.Context, r *itemReader, _ []string) (string, error) {
	n := 0
	err := dpkgInstalled(r, func(pkg) { n++ })
	if errors.Is(err, os.ErrNotExist) {
		return "", itemNotApplicable("geen dpkg op deze node")
	}
	if err != nil {
		return "", err
	}
	return strconv.Itoa(n), nil
}

// dpkgInstalled reads the status file of dpkg and gives every installed
// package to each. Without dpkg the error is os.ErrNotExist.
func dpkgInstalled(r *itemReader, each func(pkg)) error {
	f, err := os.Open(r.path("/var/lib/dpkg/status"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	cur, installed := pkg{Manager: "dpkg"}, false
	flush := func() {
		if installed && cur.Name != "" {
			each(cur)
		}
		cur, installed = pkg{Manager: "dpkg"}, false
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			flush()
			continue
		}
		k, v, ok := strings.Cut(line, ": ")
		if !ok {
			continue
		}
		switch k {
		case "Package":
			cur.Name = v
		case "Status":
			installed = strings.HasSuffix(v, " installed")
		case "Version":
			cur.Version = v
		case "Architecture":
			cur.Arch = v
		case "Installed-Size":
			kb, _ := strconv.ParseInt(v, 10, 64)
			cur.Size = kb * 1024
		}
	}
	flush()
	return sc.Err()
}

// itemFileCksum gives the POSIX cksum (CRC) of a file, or its sha256 in
// hex: vfs.file.cksum[file,<crc32|sha256>].
func itemFileCksum(_ context.Context, r *itemReader, p []string) (string, error) {
	path, err := r.filePath(p)
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	var h hash.Hash
	switch param(p, 1) {
	case "", "crc32":
		return posixCksum(f)
	case "md5":
		// MD5 is not offered; the Zabbix templates use sha256.
		return "", errors.New("md5 wordt niet ondersteund; gebruik sha256")
	case "sha256":
		h = sha256.New()
	default:
		return "", fmt.Errorf("onbekende modus %q", param(p, 1))
	}
	if _, err := io.Copy(h, io.LimitReader(f, 1<<30)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// posixCksum is the CRC of cksum(1): polynomial 0x04C11DB7, MSB first,
// with the length appended and the result inverted.
func posixCksum(rd io.Reader) (string, error) {
	var table [256]uint32
	for i := range table {
		c := uint32(i) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04C11DB7
			} else {
				c <<= 1
			}
		}
		table[i] = c
	}
	var crc uint32
	var n uint64
	buf := make([]byte, 64*1024)
	br := io.LimitReader(rd, 1<<30)
	for {
		k, err := br.Read(buf)
		for _, b := range buf[:k] {
			crc = crc<<8 ^ table[byte(crc>>24)^b]
		}
		n += uint64(k)
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	for l := n; l > 0; l >>= 8 {
		crc = crc<<8 ^ table[byte(crc>>24)^byte(l)]
	}
	return strconv.FormatUint(uint64(^crc), 10), nil
}

// NativeItemKeys lists the item keys the agent answers itself, for the
// monitoring tests that check imported templates against them.
func NativeItemKeys() []string {
	out := make([]string, 0, len(nativeItems))
	for k := range nativeItems {
		out = append(out, k)
	}
	return out
}
