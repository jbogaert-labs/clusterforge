package monproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vmware/govmomi"
	"github.com/vmware/govmomi/session"
	"github.com/vmware/govmomi/view"
	"github.com/vmware/govmomi/vim25"
	"github.com/vmware/govmomi/vim25/mo"
	"github.com/vmware/govmomi/vim25/soap"
)

// VMware items: the simple checks vmware.* of Zabbix, read from vCenter
// or ESXi through the vSphere API. A collector per URL and user logs in
// once, reads the hypervisors, virtual machines and datastores in one
// go and keeps that for a minute, so a template with hundreds of items
// costs one inventory read per minute, as the VMware collector of
// Zabbix does. The URL is the first key parameter ({$VMWARE.URL}); the
// user and password come from params.username and params.password.

const vmwareCacheFor = time.Minute

type vmwareData struct {
	about      map[string]string
	hosts      []mo.HostSystem
	vms        []mo.VirtualMachine
	datastores []mo.Datastore
	clusters   map[string]string // host moref -> cluster name
}

type vmwareCollector struct {
	mu     sync.Mutex
	client *govmomi.Client
	data   *vmwareData
	at     time.Time
}

var (
	vmwareMu         sync.Mutex
	vmwareCollectors = map[string]*vmwareCollector{}
)

func vmwareFor(rawURL, user string) *vmwareCollector {
	vmwareMu.Lock()
	defer vmwareMu.Unlock()
	k := rawURL + "\x00" + user
	c := vmwareCollectors[k]
	if c == nil {
		c = &vmwareCollector{}
		vmwareCollectors[k] = c
	}
	return c
}

// inventory gives the cached data, reading it again when it is older
// than a minute.
func (c *vmwareCollector) inventory(ctx context.Context, rawURL, user, password, thumbprint string, to time.Duration) (*vmwareData, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.data != nil && time.Since(c.at) < vmwareCacheFor {
		return c.data, nil
	}
	ctx, cancel := context.WithTimeout(ctx, max(to, 20*time.Second))
	defer cancel()
	if c.client == nil || !c.alive(ctx) {
		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return nil, fmt.Errorf("vmware: ongeldige URL %q (https://vcenter/sdk)", rawURL)
		}
		if u.Path == "" || u.Path == "/" {
			u.Path = "/sdk"
		}
		sc := soap.NewClient(u, false)
		if thumbprint != "" {
			// A self-signed vCenter certificate is trusted by its SHA-1
			// or SHA-256 thumbprint ({$VMWARE.THUMBPRINT}), never blindly.
			sc.SetThumbprint(u.Host, thumbprint)
		}
		vc, err := vim25.NewClient(ctx, sc)
		if err != nil {
			return nil, fmt.Errorf("vmware: verbinden: %w", err)
		}
		cl := &govmomi.Client{Client: vc, SessionManager: session.NewManager(vc)}
		if err := cl.Login(ctx, url.UserPassword(user, password)); err != nil {
			return nil, fmt.Errorf("vmware: aanmelden: %w", err)
		}
		c.client = cl
	}
	d, err := readVMware(ctx, c.client)
	if err != nil {
		c.client = nil
		return nil, err
	}
	c.data, c.at = d, time.Now()
	return d, nil
}

func (c *vmwareCollector) alive(ctx context.Context) bool {
	ok, err := c.client.SessionManager.SessionIsActive(ctx)
	return err == nil && ok
}

func readVMware(ctx context.Context, cl *govmomi.Client) (*vmwareData, error) {
	about := cl.ServiceContent.About
	d := &vmwareData{about: map[string]string{"version": about.Version, "fullname": about.FullName, "build": about.Build,
		"apitype": about.ApiType, "vendor": about.Vendor, "instanceuuid": about.InstanceUuid}, clusters: map[string]string{}}
	m := view.NewManager(cl.Client)
	v, err := m.CreateContainerView(ctx, cl.ServiceContent.RootFolder, []string{"HostSystem", "VirtualMachine", "Datastore", "ClusterComputeResource"}, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = v.Destroy(context.WithoutCancel(ctx)) }()
	if err := v.Retrieve(ctx, []string{"HostSystem"}, []string{"name", "summary", "hardware.systemInfo", "parent"}, &d.hosts); err != nil {
		return nil, fmt.Errorf("vmware: hypervisors: %w", err)
	}
	if err := v.Retrieve(ctx, []string{"VirtualMachine"}, []string{"name", "summary", "runtime", "config.uuid", "config.instanceUuid"}, &d.vms); err != nil {
		return nil, fmt.Errorf("vmware: virtuele machines: %w", err)
	}
	if err := v.Retrieve(ctx, []string{"Datastore"}, []string{"name", "summary"}, &d.datastores); err != nil {
		return nil, fmt.Errorf("vmware: datastores: %w", err)
	}
	var clusters []mo.ClusterComputeResource
	if err := v.Retrieve(ctx, []string{"ClusterComputeResource"}, []string{"name", "host"}, &clusters); err == nil {
		for _, c := range clusters {
			for _, h := range c.Host {
				d.clusters[h.Value] = c.Name
			}
		}
	}
	return d, nil
}

func (d *vmwareData) host(uuid string) (*mo.HostSystem, error) {
	for i := range d.hosts {
		h := &d.hosts[i]
		if h.Summary.Hardware != nil && strings.EqualFold(h.Summary.Hardware.Uuid, uuid) || h.Name == uuid {
			return h, nil
		}
	}
	return nil, fmt.Errorf("vmware: hypervisor %s niet gevonden", uuid)
}

func (d *vmwareData) vm(uuid string) (*mo.VirtualMachine, error) {
	for i := range d.vms {
		v := &d.vms[i]
		if v.Config != nil && (strings.EqualFold(v.Config.Uuid, uuid) || strings.EqualFold(v.Config.InstanceUuid, uuid)) || v.Name == uuid {
			return v, nil
		}
	}
	return nil, fmt.Errorf("vmware: virtuele machine %s niet gevonden", uuid)
}

func (d *vmwareData) datastore(name string) (*mo.Datastore, error) {
	for i := range d.datastores {
		if d.datastores[i].Name == name {
			return &d.datastores[i], nil
		}
	}
	return nil, fmt.Errorf("vmware: datastore %s niet gevonden", name)
}

func i64(n int64) string { return strconv.FormatInt(n, 10) }

var vmwareStatus = map[string]string{"gray": "0", "green": "1", "yellow": "2", "red": "3"}

func vmwareCheck(ctx context.Context, name string, param func(int) string, params map[string]any, to time.Duration) (string, error) {
	rawURL := param(0)
	user := str(params, "username")
	if rawURL == "" || user == "" {
		return "", errors.New("vmware: geef de URL ({$VMWARE.URL}) en username/password ({$VMWARE.USERNAME}, {$VMWARE.PASSWORD})")
	}
	d, err := vmwareFor(rawURL, user).inventory(ctx, rawURL, user, str(params, "password"), str(params, "thumbprint"), to)
	if err != nil {
		return "", err
	}
	switch name {
	case "vmware.version":
		return d.about["version"], nil
	case "vmware.fullname":
		return d.about["fullname"], nil
	case "vmware.about":
		b, err := json.Marshal(d.about)
		return string(b), err
	case "vmware.hv.discovery":
		out := []map[string]string{}
		for _, h := range d.hosts {
			if h.Summary.Hardware == nil {
				continue
			}
			out = append(out, map[string]string{"{#HV.UUID}": h.Summary.Hardware.Uuid, "{#HV.ID}": h.Self.Value, "{#HV.NAME}": h.Name,
				"{#CLUSTER.NAME}": d.clusters[h.Self.Value], "{#HV.IP}": h.Name})
		}
		b, err := json.Marshal(out)
		return string(b), err
	case "vmware.vm.discovery":
		out := []map[string]string{}
		for _, v := range d.vms {
			if v.Config == nil {
				continue
			}
			hv := ""
			if v.Runtime.Host != nil {
				for _, h := range d.hosts {
					if h.Self.Value == v.Runtime.Host.Value {
						hv = h.Name
					}
				}
			}
			out = append(out, map[string]string{"{#VM.UUID}": v.Config.Uuid, "{#VM.ID}": v.Self.Value, "{#VM.NAME}": v.Name,
				"{#HV.NAME}": hv, "{#VM.POWERSTATE}": string(v.Runtime.PowerState)})
		}
		b, err := json.Marshal(out)
		return string(b), err
	case "vmware.datastore.discovery":
		out := []map[string]string{}
		for _, ds := range d.datastores {
			out = append(out, map[string]string{"{#DATASTORE}": ds.Name, "{#DATASTORE.TYPE}": ds.Summary.Type,
				"{#DATASTORE.UUID}": ds.Self.Value})
		}
		b, err := json.Marshal(out)
		return string(b), err
	case "vmware.datastore.size":
		ds, err := d.datastore(param(1))
		if err != nil {
			return "", err
		}
		s := ds.Summary
		switch cmpOr(param(2), "total") {
		case "total":
			return i64(s.Capacity), nil
		case "free":
			return i64(s.FreeSpace), nil
		case "pfree":
			if s.Capacity == 0 {
				return "0", nil
			}
			return strconv.FormatFloat(100*float64(s.FreeSpace)/float64(s.Capacity), 'f', 2, 64), nil
		case "uncommitted":
			return i64(s.Uncommitted), nil
		}
		return "", fmt.Errorf("vmware: modus %q onbekend", param(2))
	}
	if strings.HasPrefix(name, "vmware.hv.") {
		h, err := d.host(param(1))
		if err != nil {
			return "", err
		}
		s := h.Summary
		switch name {
		case "vmware.hv.cpu.usage":
			return i64(int64(s.QuickStats.OverallCpuUsage) * 1_000_000), nil
		case "vmware.hv.memory.used":
			return i64(int64(s.QuickStats.OverallMemoryUsage) << 20), nil
		case "vmware.hv.uptime":
			return i64(int64(s.QuickStats.Uptime)), nil
		case "vmware.hv.status":
			return cmpOr(vmwareStatus[string(s.OverallStatus)], "0"), nil
		case "vmware.hv.fullname":
			if s.Config.Product != nil {
				return s.Config.Product.FullName, nil
			}
			return "", nil
		case "vmware.hv.version":
			if s.Config.Product != nil {
				return s.Config.Product.Version, nil
			}
			return "", nil
		case "vmware.hv.cluster.name":
			return d.clusters[h.Self.Value], nil
		case "vmware.hv.vm.num":
			n := 0
			for _, v := range d.vms {
				if v.Runtime.Host != nil && v.Runtime.Host.Value == h.Self.Value {
					n++
				}
			}
			return strconv.Itoa(n), nil
		}
		if s.Hardware != nil {
			switch name {
			case "vmware.hv.hw.cpu.num":
				return strconv.Itoa(int(s.Hardware.NumCpuCores)), nil
			case "vmware.hv.hw.cpu.threads":
				return strconv.Itoa(int(s.Hardware.NumCpuThreads)), nil
			case "vmware.hv.hw.cpu.freq":
				return i64(int64(s.Hardware.CpuMhz) * 1_000_000), nil
			case "vmware.hv.hw.cpu.model":
				return s.Hardware.CpuModel, nil
			case "vmware.hv.hw.memory":
				return i64(s.Hardware.MemorySize), nil
			case "vmware.hv.hw.model":
				return s.Hardware.Model, nil
			case "vmware.hv.hw.vendor":
				return s.Hardware.Vendor, nil
			case "vmware.hv.hw.uuid":
				return s.Hardware.Uuid, nil
			}
		}
	}
	if strings.HasPrefix(name, "vmware.vm.") {
		v, err := d.vm(param(1))
		if err != nil {
			return "", err
		}
		s := v.Summary
		switch name {
		case "vmware.vm.cpu.num":
			return strconv.Itoa(int(s.Config.NumCpu)), nil
		case "vmware.vm.cpu.usage":
			return i64(int64(s.QuickStats.OverallCpuUsage) * 1_000_000), nil
		case "vmware.vm.memory.size":
			return i64(int64(s.Config.MemorySizeMB) << 20), nil
		case "vmware.vm.memory.size.usage.guest":
			return i64(int64(s.QuickStats.GuestMemoryUsage) << 20), nil
		case "vmware.vm.memory.size.usage.host":
			return i64(int64(s.QuickStats.HostMemoryUsage) << 20), nil
		case "vmware.vm.memory.size.ballooned":
			return i64(int64(s.QuickStats.BalloonedMemory) << 20), nil
		case "vmware.vm.powerstate":
			return map[string]string{"poweredOff": "0", "poweredOn": "1", "suspended": "2"}[string(v.Runtime.PowerState)], nil
		case "vmware.vm.uptime":
			return i64(int64(s.QuickStats.UptimeSeconds)), nil
		case "vmware.vm.storage.committed":
			if s.Storage != nil {
				return i64(s.Storage.Committed), nil
			}
			return "0", nil
		case "vmware.vm.storage.uncommitted":
			if s.Storage != nil {
				return i64(s.Storage.Uncommitted), nil
			}
			return "0", nil
		case "vmware.vm.name":
			return v.Name, nil
		case "vmware.vm.hv.name":
			if v.Runtime.Host != nil {
				for _, h := range d.hosts {
					if h.Self.Value == v.Runtime.Host.Value {
						return h.Name, nil
					}
				}
			}
			return "", nil
		case "vmware.vm.guest.osuptime":
			return i64(int64(s.QuickStats.UptimeSeconds)), nil
		}
	}
	return "", fmt.Errorf("%w: %s", errUnsupported, name)
}
