package monproxy

import (
	"context"
	"encoding/json"
	"net"
	"strconv"
	"testing"

	"github.com/bougou/go-ipmi/pkg/bmc"
	"github.com/bougou/go-ipmi/pkg/clock"
	"github.com/bougou/go-ipmi/pkg/hal/mock"
	"github.com/bougou/go-ipmi/pkg/handlers"
	"github.com/bougou/go-ipmi/pkg/server"
	"github.com/bougou/go-ipmi/pkg/transport/udp"
	"github.com/bougou/go-ipmi/pkg/types"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// bmcServer starts the reference BMC of go-ipmi with one temperature
// sensor "CPU Temp" that reads 0x30 (48 degrees C).
func bmcServer(t *testing.T) (string, int) {
	t.Helper()
	m := mock.New()
	name := []byte("CPU Temp")
	full := types.SDRFull{
		GeneratorID:            0x20,
		SensorNumber:           1,
		SensorType:             types.SensorTypeTemperature,
		SensorEventReadingType: types.EventReadingTypeThreshold,
		SensorUnit:             types.SensorUnit{BaseUnit: types.SensorUnitType_DegreesC},
		ReadingFactors:         types.ReadingFactors{M: 1},
		IDStringTypeLength:     types.TypeLength(0xC0 | len(name)),
		IDStringBytes:          name,
	}
	if err := m.Storage().SDR().Write(context.Background(), 1, full.Pack(1)); err != nil {
		t.Fatal(err)
	}
	reg := handlers.NewRegistry()
	handlers.RegisterAllHandlers(reg)
	reg.RegisterFunc(types.CommandGetSensorReading, func(ctx context.Context, hctx *handlers.HandlerContext, data []byte) ([]byte, types.CompletionCode, error) {
		return []byte{0x30, 0xc0, 0x00}, types.CodeOK, nil
	})
	b := bmc.New(bmc.DeviceInfo{IPMIVersion: 0x20}, [16]byte{}, m, bmc.WithClock(clock.Real))
	user, err := b.Users.Add(2, "monitor")
	if err != nil {
		t.Fatal(err)
	}
	user.SetPassword([]byte("secret"))
	user.Enabled = true
	user.ChannelAccess[1] = bmc.UserChannelAccess{MaxPrivilege: bmc.PrivilegeLevelAdministrator, Enabled: true}
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	srv := server.NewServer(b, udp.Wrap(pc), server.WithHandlerRegistry(reg))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	t.Cleanup(func() { _ = srv.Close() })
	go func() { _ = srv.Serve(ctx) }()
	a := pc.LocalAddr().(*net.UDPAddr)
	return a.IP.String(), a.Port
}

func TestIPMI(t *testing.T) {
	host, port := bmcServer(t)
	conf := map[string]any{"user": "monitor", "password": "secret", "port": strconv.Itoa(port)}
	req := monitor.CheckRequest{Key: "cpu.temp", Address: host, Timeout: 5,
		Params: map[string]any{"ipmi": conf, "ipmi_sensor": "CPU Temp"}}
	if v, err := runCheck(context.Background(), req); err != nil || v != "48" {
		t.Fatalf("sensor: %q %v", v, err)
	}
	req.Key = "ipmi.get"
	v, err := runCheck(context.Background(), req)
	var list []map[string]any
	if err != nil || json.Unmarshal([]byte(v), &list) != nil || len(list) != 1 || list[0]["name"] != "CPU Temp" || list[0]["value"] != float64(48) {
		t.Fatalf("ipmi.get: %s %v", v, err)
	}
	req.Key, req.Params["ipmi_sensor"] = "x", "Nope"
	if _, err := runCheck(context.Background(), req); err == nil {
		t.Fatal("unknown sensor answered")
	}
	conf["password"] = "wrong"
	req.Params["ipmi_sensor"] = "CPU Temp"
	if _, err := runCheck(context.Background(), req); err == nil {
		t.Fatal("wrong password accepted")
	}
	delete(conf, "user")
	if _, err := runCheck(context.Background(), req); err == nil {
		t.Fatal("no user accepted")
	}
}
