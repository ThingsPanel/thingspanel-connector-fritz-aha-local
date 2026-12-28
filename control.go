package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ControlAsset is provisioned by the operator only, after approving a specific
// non-critical plug and its current downstream load. No controls by default.
type ControlAsset struct {
	Endpoint string `json:"endpoint"`
	AIN      string `json:"ain"`
}

func parseControlAssets(raw string) (map[string]ControlAsset, error) {
	out := map[string]ControlAsset{}
	if strings.TrimSpace(raw) == "" {
		return out, nil
	}
	d := json.NewDecoder(strings.NewReader(raw))
	open, err := d.Token()
	if err != nil || open != json.Delim('{') {
		return nil, errors.New("invalid control asset list")
	}
	for d.More() {
		key, err := d.Token()
		id, ok := key.(string)
		if err != nil || !ok || !safeTopicPart(id) {
			return nil, errors.New("invalid control asset binding")
		}
		if _, exists := out[id]; exists || len(out) >= 128 {
			return nil, errors.New("duplicate or excessive control assets")
		}
		var a ControlAsset
		d.DisallowUnknownFields()
		if err := d.Decode(&a); err != nil {
			return nil, errors.New("invalid control asset")
		}
		if !validControlEndpoint(a.Endpoint) || normalize(a.AIN) != a.AIN || !safeTopicPart(a.AIN) {
			return nil, errors.New("invalid control endpoint or AIN")
		}
		out[id] = a
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') {
		return nil, errors.New("invalid control asset list")
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("unexpected control asset data")
	}
	return out, nil
}

func safeTopicPart(s string) bool {
	return s != "" && len(s) <= 128 && !strings.ContainsAny(s, "/#+\x00\r\n\t ")
}
func validControlEndpoint(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery
}

func controlAuthorized(assets map[string]ControlAsset, id string, b *binding) bool {
	a, ok := assets[id]
	optIn, _ := b.raw["enable_switch_control"].(bool)
	active, _ := b.raw["platform_active"].(bool)
	return ok && optIn && active && b.config.API == "aha" && validControlEndpoint(b.config.Endpoint) &&
		a.Endpoint == b.config.Endpoint && b.config.StaticDeviceID != "" &&
		b.config.StaticDeviceID == b.remoteID && a.AIN == b.remoteID
}

type switchDevice struct {
	Identifier   string   `xml:"identifier,attr"`
	Manufacturer string   `xml:"manufacturer,attr"`
	Product      string   `xml:"productname,attr"`
	Mask         string   `xml:"functionbitmask,attr"`
	Present      []string `xml:"present"`
	Busy         []string `xml:"txbusy"`
	State        []string `xml:"switch>state"`
	Lock         []string `xml:"switch>lock"`
	DeviceLock   []string `xml:"switch>devicelock"`
}

// Validate exact identity and the documented legacy switch socket capability
// before *and* after writing. Smart Energy 250, groups, REST and all non-plug
// models are excluded, regardless of arbitrary switch-like telemetry fields.
func single(v []string, expected string) bool { return len(v) == 1 && v[0] == expected }

// Reject duplicate attribute names and multiple XML roots before decoding the
// vendor response. Unknown optional device fields remain harmless.
func strictXML(body []byte) bool {
	d := xml.NewDecoder(bytes.NewReader(body))
	depth, roots := 0, 0
	for {
		t, e := d.Token()
		if e == io.EOF {
			return depth == 0 && roots == 1
		}
		if e != nil {
			return false
		}
		switch v := t.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
			}
			depth++
			seen := map[xml.Name]bool{}
			for _, a := range v.Attr {
				if seen[a.Name] {
					return false
				}
				seen[a.Name] = true
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(v)) != "" {
				return false
			}
		case xml.Directive:
			return false
		}
	}
}

func readPlugState(ctx context.Context, c pollConfig, client *http.Client, sid, ain string) (bool, error) {
	q := url.Values{"switchcmd": {"getdevicelistinfos"}, "sid": {sid}}
	body, status, err := request(ctx, client, http.MethodGet, c.Endpoint+"/webservices/homeautoswitch.lua?"+q.Encode(), "", "")
	if err != nil || status != 200 {
		return false, errors.New("switch state unavailable")
	}
	var list struct {
		XMLName xml.Name       `xml:"devicelist"`
		Devices []switchDevice `xml:"device"`
		Groups  []struct {
			Identifier string `xml:"identifier,attr"`
		} `xml:"group"`
	}
	if !strictXML(body) || xml.Unmarshal(body, &list) != nil || len(list.Devices)+len(list.Groups) > 10000 {
		return false, errors.New("invalid switch identity response")
	}
	for _, g := range list.Groups {
		if normalize(g.Identifier) == ain {
			return false, errors.New("group control forbidden")
		}
	}
	var found *switchDevice
	for _, d := range list.Devices {
		if normalize(d.Identifier) != ain {
			continue
		}
		if found != nil {
			return false, errors.New("ambiguous switch identity")
		}
		v := d
		found = &v
	}
	if found == nil {
		return false, errors.New("switch identity missing")
	}
	d := found
	mask, err := strconv.ParseUint(d.Mask, 10, 64)
	if err != nil || mask&(1<<9) == 0 || d.Manufacturer != "AVM" ||
		(d.Product != "FRITZ!DECT 200" && d.Product != "FRITZ!DECT 210") ||
		!single(d.Present, "1") || (len(d.Busy) != 0 && !single(d.Busy, "0")) ||
		!single(d.Lock, "0") || !single(d.DeviceLock, "0") || (!single(d.State, "0") && !single(d.State, "1")) {
		return false, errors.New("switch capability/state not explicitly safe")
	}
	return single(d.State, "1"), nil
}

// applySwitch has no automatic mutation retries. The upstream setter's response
// is not treated as a successful control until a separate identity-checked
// list read independently confirms the desired switch state.
func applySwitch(ctx context.Context, c pollConfig, client *http.Client, ain string, want bool) error {
	if !validControlEndpoint(c.Endpoint) || c.API != "aha" || ain == "" || ain != c.StaticDeviceID {
		return errors.New("invalid switch target")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	sid, err := login(ctx, c, client)
	if err != nil {
		return errors.New("switch authentication failed")
	}
	if _, err := readPlugState(ctx, c, client, sid, ain); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errors.New("command authority revoked")
	}
	op, expected := "setswitchoff", "0"
	if want {
		op, expected = "setswitchon", "1"
	}
	q := url.Values{"switchcmd": {op}, "sid": {sid}, "ain": {ain}}
	body, status, err := request(ctx, client, http.MethodGet, c.Endpoint+"/webservices/homeautoswitch.lua?"+q.Encode(), "", "")
	if err != nil || status != 200 || strings.TrimSpace(string(body)) != expected {
		return errors.New("switch write unconfirmed; do not retry automatically")
	}
	got, err := readPlugState(ctx, c, client, sid, ain)
	if err != nil || got != want {
		return errors.New("switch verification failed; inspect device before retry")
	}
	return nil
}
