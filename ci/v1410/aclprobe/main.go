// Test-only stock broker scoped ACL probe. No production endpoints, no output
// of credentials/topics, no vendor mutation. Input is private fixture JSON.
package main

import (
	"encoding/json"
	"fmt"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"os"
	"strings"
	"time"
)

type fixture struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Own      string `json:"own"`
	Other    string `json:"other"`
	Mode     string `json:"mode"`
}

func require(v bool, label string) {
	if !v {
		fmt.Println("FAIL_GATE CONTROL " + label)
		os.Exit(1)
	}
}
func main() {
	var f fixture
	require(json.NewDecoder(os.Stdin).Decode(&f) == nil, "probe private fixture read")
	for _, s := range []string{f.Username, f.Own, f.Other} {
		require(s != "" && !strings.ContainsAny(s, "/# +\x00\r\n"), "probe fixture scope")
	}
	require(f.Own != f.Other && (f.Mode == "acl" || f.Mode == "revoked"), "probe fixture purpose")
	opts := mqtt.NewClientOptions().AddBroker("tcp://127.0.0.1:58148").SetClientID(fmt.Sprintf("tp819-p017-acl-probe-%d", time.Now().UnixNano())).SetUsername(f.Username).SetPassword(f.Password).SetAutoReconnect(false).SetCleanSession(true).SetConnectTimeout(5 * time.Second)
	c := mqtt.NewClient(opts)
	t := c.Connect()
	require(t.WaitTimeout(7*time.Second), "probe broker CONNACK observed")
	if f.Mode == "revoked" {
		require(t.Error() != nil, "revoked device credential denied by broker")
		fmt.Println("PASS CONTROL revoked device credential denied by broker")
		return
	}
	require(t.Error() == nil, "scoped device credential authenticated to broker")
	defer c.Disconnect(100)
	own := "plugin/fritz-aha-local/devices/command/" + f.Own + "/+"
	other := "plugin/fritz-aha-local/devices/command/" + f.Other + "/+"
	seen := make(chan bool, 4)
	sub := func(filter string, qos byte) {
		tok := c.Subscribe(filter, 1, func(_ mqtt.Client, _ mqtt.Message) {
			select {
			case seen <- true:
			default:
			}
		})
		require(tok.WaitTimeout(5*time.Second) && tok.Error() == nil, "probe broker SUBACK observed")
		typed, ok := tok.(*mqtt.SubscribeToken)
		require(ok && typed.Result()[filter] == qos, "probe scope SUBACK matches")
	}
	sub(own, 1)
	sub(other, 0x80)
	sub("plugin/fritz-aha-local/devices/command/+/+", 0x80)
	fmt.Println("PASS CONTROL stock broker exact command scope grant and foreign denial")
	// A device principal does not have publisher authority for command topics.
	// Test denial using a harmless fixture-only marker, never a valid command.
	// A denied publish may disconnect or acknowledge-and-drop: no message may arrive.
	topic := "plugin/fritz-aha-local/devices/command/" + f.Own + "/tp819-retained-invalid-marker"
	p := c.Publish(topic, 1, true, []byte(`{"fixture_marker":true}`))
	p.WaitTimeout(2 * time.Second)
	select {
	case <-seen:
		require(false, "unauthorized retained injection absent")
	case <-time.After(2 * time.Second):
	}
	fmt.Println("PASS CONTROL unauthorized retained injection absent")
}
