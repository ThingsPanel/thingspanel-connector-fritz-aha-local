package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func TestStrictSwitchCommand(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		want    bool
		success bool
	}{
		{`{"method":"set_switch","params":{"switch_state":true}}`, true, true},
		{`{"params":{"switch_state":false},"method":"set_switch"}`, false, true},
		{`{"method":"toggle","params":{"switch_state":true}}`, false, false},
		{`{"method":"set_switch","params":{"switch_state":"false"}}`, false, false},
		{`{"method":"set_switch","params":{"switch_state":true,"switch_state":false}}`, false, false},
		{`{"method":"set_switch","method":"set_switch","params":{"switch_state":true}}`, false, false},
		{`{"method":"set_switch","params":{"switch_state":true,"ain":"x"}}`, false, false},
		{`{"method":"set_switch","params":{"switch_state":true},"device_id":"x"}`, false, false},
		{`{"method":"set_switch","params":{"switch_state":true}}{}`, false, false},
	} {
		got, e := decodeSwitchCommand([]byte(tc.raw))
		if (e == nil) != tc.success || (tc.success && got != tc.want) {
			t.Errorf("wrong validation %s got %v error %v", tc.raw, got, e)
		}
	}
}

func TestScopedMQTTCommandAndReadback(t *testing.T) {
	path, err := exec.LookPath("mosquitto")
	if err != nil {
		t.Skip("local mosquitto unavailable")
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr, port := l.Addr().String(), l.Addr().(*net.TCPAddr).Port
	l.Close()
	file := filepath.Join(t.TempDir(), "mosquitto.conf")
	if e := os.WriteFile(file, []byte(fmt.Sprintf("listener %d 127.0.0.1\nallow_anonymous true\npersistence false\n", port)), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-c", file)
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if e == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("broker not ready")
		}
		time.Sleep(25 * time.Millisecond)
	}
	broker := "tcp://" + addr
	peer := mqtt.NewClient(mqtt.NewClientOptions().AddBroker(broker).SetClientID("tp819-p017-command-fixture").SetAutoReconnect(false))
	p := peer.Connect()
	if !p.WaitTimeout(3*time.Second) || p.Error() != nil {
		t.Fatal("peer connect")
	}
	defer peer.Disconnect(100)
	responses := make(chan string, 8)
	q := peer.Subscribe("devices/command/response/+", 1, func(_ mqtt.Client, m mqtt.Message) { responses <- m.Topic() + " " + string(m.Payload()) })
	if !q.WaitTimeout(3*time.Second) || q.Error() != nil {
		t.Fatal("peer subscribe")
	}
	var writes, reads atomic.Int32
	var state atomic.Bool
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login_sid.lua":
			fmt.Fprint(w, `<SessionInfo><SID>0123456789abcdef</SID></SessionInfo>`)
		case "/webservices/homeautoswitch.lua":
			q := r.URL.Query()
			if q.Get("sid") != "0123456789abcdef" {
				http.Error(w, "auth", 403)
				return
			}
			switch q.Get("switchcmd") {
			case "getdevicelistinfos":
				reads.Add(1)
				v := "0"
				if state.Load() {
					v = "1"
				}
				fmt.Fprint(w, controlFixture(v))
			case "setswitchon", "setswitchoff":
				if q.Get("ain") != "087611234567" {
					http.Error(w, "target", 403)
					return
				}
				writes.Add(1)
				state.Store(q.Get("switchcmd") == "setswitchon")
				v := "0"
				if state.Load() {
					v = "1"
				}
				fmt.Fprint(w, v)
			default:
				http.Error(w, "unsupported", 403)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	h := newHandler(sdk.ConnectorInfo{ServiceIdentifier: "fritz-aha-local", MQTTBroker: broker})
	defer h.clearBindings()
	h.controlAssets = map[string]ControlAsset{"binding-1": {Endpoint: upstream.URL, AIN: "087611234567"}}
	h.controlClientOverride = func(pollConfig) *http.Client { return upstream.Client() }
	h.controlFreshUntil = time.Now().Add(time.Minute)
	config := fixtureVoucher(upstream.URL, "aha", "087611234567")
	config["platform_device_number"] = "svc-actual"
	config["enable_switch_control"] = true
	config["platform_active"] = true
	if e := h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "binding-1", AccessToken: "fixture-token", DeviceConfig: config}); e != nil {
		t.Fatal(e)
	}
	// Pre-seed a valid looking retained command before the exact subscription.
	// The broker delivers it with RETAIN set; it must never reach the vendor.
	stale := peer.Publish("plugin/fritz-aha-local/devices/command/svc-actual/stale-before-subscribe", 1, true, []byte(`{"method":"set_switch","params":{"switch_state":true}}`))
	if !stale.WaitTimeout(2*time.Second) || stale.Error() != nil {
		t.Fatal("retained fixture seed")
	}
	h.mu.Lock()
	e = h.publishLocked("binding-1", h.bound["binding-1"], map[string]any{"switch_state": false}, true)
	subscribed := h.bound["binding-1"].controlSubscribed
	h.mu.Unlock()
	if e != nil || !subscribed {
		t.Fatal("scoped subscribe", e)
	}
	time.Sleep(150 * time.Millisecond)
	if writes.Load() != 0 {
		t.Fatal("retained command reached vendor")
	}
	select {
	case r := <-responses:
		t.Fatal("retained command generated receipt", r)
	default:
	}

	send := func(id, topic, stringPayload string, retain bool) {
		t.Helper()
		tok := peer.Publish("plugin/fritz-aha-local/devices/command/"+topic+"/"+id, 1, retain, []byte(stringPayload))
		if !tok.WaitTimeout(2*time.Second) || tok.Error() != nil {
			t.Fatal("command publish")
		}
	}
	payload := `{"method":"set_switch","params":{"switch_state":true}}`
	send("wrong", "external-number", payload, false)
	time.Sleep(90 * time.Millisecond)
	if writes.Load() != 0 {
		t.Fatal("wrong platform device topic reached vendor")
	}
	send("ok", "svc-actual", payload, false)
	select {
	case m := <-responses:
		if m != `devices/command/response/ok {"result":0}` {
			t.Fatal(m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing verified receipt")
	}
	if writes.Load() != 1 || reads.Load() != 2 || !state.Load() {
		t.Fatalf("expected 1 write & 2 reads %d/%d", writes.Load(), reads.Load())
	}
	send("ok", "svc-actual", payload, false)
	time.Sleep(90 * time.Millisecond)
	if writes.Load() != 1 {
		t.Fatal("duplicate command applied")
	}
	// Revoke exact binding and ensure future commands cannot reach the plug.
	if e := h.OnDeviceDelete(ctx, sdk.DeviceDeleteRequest{DeviceID: "binding-1"}); e != nil {
		t.Fatal(e)
	}
	send("after-delete", "svc-actual", strings.ReplaceAll(payload, "true", "false"), false)
	time.Sleep(90 * time.Millisecond)
	if writes.Load() != 1 {
		t.Fatal("control after unbind")
	}
}

func TestControlSubackRequiresExactQoS1(t *testing.T) {
	filter := "plugin/fritz-aha-local/devices/command/svc-actual/+"
	for _, r := range []map[string]byte{nil, {}, {filter: 0x80}, {filter: 0}, {filter: 2}, {"other": 1}} {
		if grantedControlQoS1(r, filter) {
			t.Fatalf("denied or wrong filter accepted")
		}
	}
	if !grantedControlQoS1(map[string]byte{filter: 1}, filter) {
		t.Fatal("grant not accepted")
	}
}
