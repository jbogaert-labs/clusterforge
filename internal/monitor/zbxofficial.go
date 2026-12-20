package monitor

import "embed"

// The official Zabbix templates ClusterForge ships as import packs; see
// zabbix/README.md for where they come from and their license.

//go:embed zabbix/*.yaml
var officialFS embed.FS

type officialPack struct {
	Key, Name, File string
}

var officialPacks = []officialPack{
	{"zabbix-linux", "Linux by agent (based on Zabbix 7.0)", "zabbix/linux_by_zabbix_agent.yaml"},
	{"zabbix-proxmox", "Proxmox VE by HTTP (based on Zabbix 7.0)", "zabbix/proxmox_ve_by_http.yaml"},
	{"zabbix-snmp-generic", "Network Generic Device by SNMP (based on Zabbix 7.0)", "zabbix/network_generic_device_by_snmp.yaml"},
	{"zabbix-opnsense-snmp", "OPNsense by SNMP (based on Zabbix 7.0)", "zabbix/opnsense_by_snmp.yaml"},
}

func (p officialPack) content() string {
	b, err := officialFS.ReadFile(p.File)
	if err != nil {
		panic(err) // embedded at build time
	}
	return string(b)
}
