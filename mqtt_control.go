package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// Parse one narrowly modeled command, reject duplicate object keys, unknown
// identifiers/actions, not-boolean values, extra parameters and trailing input.
func decodeSwitchCommand(body []byte) (bool, error) {
	if len(body) > 512 {
		return false, errors.New("oversized command")
	}
	d := json.NewDecoder(bytes.NewReader(body))
	if v, e := d.Token(); e != nil || v != json.Delim('{') {
		return false, errors.New("invalid command")
	}
	seen := map[string]bool{}
	want := false
	for d.More() {
		k, e := d.Token()
		name, ok := k.(string)
		if e != nil || !ok || seen[name] {
			return false, errors.New("duplicate command field")
		}
		seen[name] = true
		switch name {
		case "method":
			v, e := d.Token()
			if e != nil || v != "set_switch" {
				return false, errors.New("unsupported command method")
			}
		case "params":
			v, e := d.Token()
			if e != nil || v != json.Delim('{') {
				return false, errors.New("invalid parameters")
			}
			k, e := d.Token()
			if e != nil || k != "switch_state" {
				return false, errors.New("unknown parameter")
			}
			v, e = d.Token()
			b, ok := v.(bool)
			if e != nil || !ok {
				return false, errors.New("boolean required")
			}
			want = b
			if v, e = d.Token(); e != nil || v != json.Delim('}') {
				return false, errors.New("unexpected parameter")
			}
		default:
			return false, errors.New("unsupported command field")
		}
	}
	if v, e := d.Token(); e != nil || v != json.Delim('}') || !seen["method"] || !seen["params"] {
		return false, errors.New("incomplete command")
	}
	if _, e := d.Token(); e != io.EOF {
		return false, errors.New("trailing command data")
	}
	return want, nil
}

// Paho's generic token can report nil error even when the broker SUBACK
// denies the exact filter (QoS 0x80). Only explicit granted QoS1 arms control;
// on denial the existing poll loop attempts the subscription again later.
func grantedControlQoS1(result map[string]byte, filter string) bool {
	qos, ok := result[filter]
	return ok && qos == 1
}
func exactCommandSubscriptionGranted(t mqtt.Token, filter string) bool {
	if !t.WaitTimeout(3*time.Second) || t.Error() != nil {
		return false
	}
	sub, ok := t.(*mqtt.SubscribeToken)
	return ok && grantedControlQoS1(sub.Result(), filter)
}

func (h *handler) handleControlMessage(id string, generation uint64, client mqtt.Client, msg mqtt.Message) {
	// No queued writes: if another poll/control/reconciliation holds the state
	// lock, drop this command rather than act after possible unbind.
	if msg.Retained() || msg.Duplicate() || msg.Qos() != 1 || !h.mu.TryLock() {
		return
	}
	b := h.bound[id]
	if b == nil || b.generation != generation || b.client != client || !client.IsConnected() ||
		!b.controlSubscribed || !controlAuthorized(h.controlAssets, id, b) || !time.Now().Before(h.controlFreshUntil) {
		h.mu.Unlock()
		return
	}
	prefix := "plugin/fritz-aha-local/devices/command/" + b.platformNumber + "/"
	if !strings.HasPrefix(msg.Topic(), prefix) {
		h.mu.Unlock()
		return
	}
	messageID := strings.TrimPrefix(msg.Topic(), prefix)
	if !safeTopicPart(messageID) {
		h.mu.Unlock()
		return
	}
	key := id + "\x00" + messageID
	if h.controlSeen[key] || len(h.controlSeen) >= 4096 {
		h.mu.Unlock()
		return
	}
	h.controlSeen[key] = true
	err := errors.New("command denied")
	want, parseErr := decodeSwitchCommand(msg.Payload())
	run := parseErr == nil && !h.controlInFlight && time.Since(h.controlLast) >= 10*time.Second
	deadline := h.controlFreshUntil
	verify := h.controlVerifyCtx
	if run {
		h.controlInFlight = true
		h.controlLast = time.Now()
	}
	h.mu.Unlock()

	if run {
		ctx, cancel := context.WithDeadline(b.controlCtx, deadline)
		var stop func() bool
		if verify != nil {
			stop = context.AfterFunc(verify, cancel)
			if verify.Err() != nil {
				cancel()
			}
		}
		httpClient := makeControlClient(b.config, h.allowedCIDRs...)
		if h.controlClientOverride != nil {
			httpClient = h.controlClientOverride(b.config)
		}
		err = applySwitch(ctx, b.config, httpClient, b.remoteID, want)
		httpClient.CloseIdleConnections()
		if stop != nil {
			stop()
		}
		cancel()
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if run {
		h.controlInFlight = false
	}
	// Rebind/deletion cancels the upstream request as soon as reconciled; no
	// success receipt is ever issued for a stale or revoked binding generation.
	if current := h.bound[id]; current != b || b.client != client || !client.IsConnected() ||
		b.controlCtx.Err() != nil || (verify != nil && verify.Err() != nil) || !time.Now().Before(h.controlFreshUntil) {
		return
	}
	result := 1
	if err == nil {
		result = 0
	}
	body, _ := json.Marshal(map[string]any{"result": result})
	t := client.Publish("devices/command/response/"+messageID, 1, false, body)
	t.WaitTimeout(3 * time.Second)
}
