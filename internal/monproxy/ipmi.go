package monproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bougou/go-ipmi/pkg/client"
	"github.com/bougou/go-ipmi/pkg/types"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// IPMI items: the proxy asks the BMC of a server over the network (IPMI
// 2.0 lanplus by default, 1.5 lan on request) for a sensor, as the IPMI
// items of Zabbix do. An item names its sensor in params.ipmi_sensor; the
// key ipmi.get gives all sensors as JSON (for discovery). The host gives
// the BMC address and the macros {$IPMI.USER}, {$IPMI.PASSWORD} and
// optionally {$IPMI.PORT}, {$IPMI.INTERFACE} (lan or lanplus) and
// {$IPMI.PRIVILEGE} (user, operator or admin).

// ipmiSensor is one sensor in the answer of ipmi.get, in the shape of
// Zabbix.
type ipmiSensor struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Sensor  ipmiTypeText `json:"sensor"`
	Reading ipmiTypeText `json:"reading"`
	State   ipmiState    `json:"state"`
	Value   any          `json:"value"`
	Units   string       `json:"units"`
}

type ipmiTypeText struct {
	Type int    `json:"type"`
	Text string `json:"text"`
}

type ipmiState struct {
	State int    `json:"state"`
	Text  string `json:"text"`
}

func ipmiClient(ctx context.Context, req monitor.CheckRequest, to time.Duration) (*client.Client, error) {
	conf, _ := req.Params["ipmi"].(map[string]any)
	get := func(k string) string { s, _ := conf[k].(string); return strings.TrimSpace(s) }
	user, pw := get("user"), get("password")
	if user == "" {
		return nil, errors.New("ipmi: zet {$IPMI.USER} en {$IPMI.PASSWORD} op de host")
	}
	host := orDefault(get("address"), req.Address)
	port := 623
	if p := get("port"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("ipmi: ongeldige poort %q", p)
		}
		port = n
	}
	c, err := client.NewClient(host, port, user, pw)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(get("interface")) {
	case "", "lanplus":
		c.WithInterface(client.InterfaceLanplus)
	case "lan":
		c.WithInterface(client.InterfaceLan)
	default:
		return nil, fmt.Errorf("ipmi: interface %q onbekend (lan of lanplus)", get("interface"))
	}
	switch strings.ToLower(get("privilege")) {
	case "user":
		c.WithMaxPrivilegeLevel(types.PrivilegeLevelUser)
	case "", "operator":
		c.WithMaxPrivilegeLevel(types.PrivilegeLevelOperator)
	case "admin", "administrator":
		c.WithMaxPrivilegeLevel(types.PrivilegeLevelAdministrator)
	default:
		return nil, fmt.Errorf("ipmi: privilege %q onbekend (user, operator of admin)", get("privilege"))
	}
	c.WithTimeout(to)
	c.WithRetry(1)
	if err := c.Connect(ctx); err != nil {
		return nil, fmt.Errorf("ipmi: verbinden met %s: %w", host, err)
	}
	return c, nil
}

func ipmiCheck(ctx context.Context, name string, req monitor.CheckRequest, to time.Duration) (string, error) {
	c, err := ipmiClient(ctx, req, to)
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Close(context.WithoutCancel(ctx)) }()
	if name == "ipmi.get" {
		list, err := c.GetSensors(ctx)
		if err != nil {
			return "", err
		}
		out := make([]ipmiSensor, 0, len(list))
		for _, s := range list {
			out = append(out, ipmiSensorJSON(s))
		}
		b, err := json.Marshal(out)
		return string(b), err
	}
	sensor := strings.TrimSpace(str(req.Params, "ipmi_sensor"))
	if sensor == "" {
		return "", errors.New("ipmi: geen sensor (ipmi_sensor)")
	}
	s, err := c.GetSensorByName(ctx, sensor)
	if err != nil {
		return "", fmt.Errorf("ipmi: sensor %q: %w", sensor, err)
	}
	return ipmiValue(s)
}

// ipmiValue is the value Zabbix gives: the converted reading of a
// threshold sensor, or the bit mask of the active states of a discrete
// one.
func ipmiValue(s *types.Sensor) (string, error) {
	if s.NotPresent || s.ScanningDisabled || !s.ReadingAvailable {
		return "", fmt.Errorf("ipmi: sensor %q geeft geen meting", s.Name)
	}
	if s.EventReadingType == types.EventReadingTypeThreshold {
		return strconv.FormatFloat(s.Value, 'f', -1, 64), nil
	}
	return strconv.Itoa(discreteMask(s)), nil
}

func discreteMask(s *types.Sensor) int {
	mask := 0
	for _, b := range s.Discrete.ActiveStates.TrueEvents() {
		mask |= 1 << b
	}
	return mask
}

func ipmiSensorJSON(s *types.Sensor) ipmiSensor {
	out := ipmiSensor{ID: s.Name, Name: s.Name,
		Sensor:  ipmiTypeText{Type: int(s.SensorType), Text: s.SensorType.String()},
		Reading: ipmiTypeText{Type: int(s.EventReadingType), Text: string(s.EventReadingType.SensorClass())},
		Units:   strings.TrimSpace(s.SensorUnit.String()),
	}
	if v, err := ipmiValue(s); err == nil {
		if s.EventReadingType == types.EventReadingTypeThreshold {
			out.Value = s.Value
		} else {
			out.Value, _ = strconv.Atoi(v)
		}
	}
	out.State = ipmiState{State: discreteMask(s), Text: strings.TrimSpace(string(s.Status()))}
	return out
}
