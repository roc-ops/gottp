package returners

import (
	"context"
	"fmt"
	"math"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/roc-ops/gottp/internal/functions/output"
	"github.com/roc-ops/gottp/internal/pyjson"
	"github.com/roc-ops/gottp/internal/sandbox"
)

// facilityNames is Python's logging.handlers.SysLogHandler.facility_names.
var facilityNames = map[string]int{
	"auth": 4, "authpriv": 10, "console": 14, "cron": 9, "daemon": 3,
	"ftp": 11, "kern": 0, "lpr": 6, "mail": 2, "news": 7, "ntp": 12,
	"security": 13, "solaris-cron": 15, "syslog": 5, "user": 1, "uucp": 8,
	"local0": 16, "local1": 17, "local2": 18, "local3": 19, "local4": 20,
	"local5": 21, "local6": 22, "local7": 23,
}

// Syslog is Python TTP's syslog returner: it sends value to syslog servers
// over UDP, one message per item, as TTP's logging SysLogHandler does.
//
// Its settings, read as TTP reads them:
//   - servers: a server's address, or (from the tag's body) a list of them.
//     Without servers nothing is sent. A comma isn't a separator:
//     servers="a,b" is one server, which doesn't resolve;
//   - port (default 514), read with Python's int();
//   - facility (default 77): a number, or one of SysLogHandler's facility
//     names (local7). A message's priority is facility<<3 | 6 (info), so
//     the default sends <622>. With any other text no message can be
//     encoded, and nothing is sent, as TTP logs each failure;
//   - path: the dotted path traverse takes each item along;
//   - iterate (default true): a list at path sends each of its items. Any
//     attribute text is true, so only the body's iterate = False turns it
//     off;
//   - interval (default 1): milliseconds to wait before each message. It
//     must be a number, from the body: TTP's interval="5" raises TypeError.
//
// value is taken as a list of items (anything else as a one-item list).
// For each server, in turn, each item that isn't empty is traversed along
// path, and what that gives is sent unless it is empty: each message is
// "<priority>" followed by the item as json.dumps writes it, its keys in
// the results' order (output.KeyOrderArg, #414). An item path doesn't fit is skipped, as
// TTP logs it and goes on; a message that can't be sent is dropped.
//
// A setting TTP fails on (port="abc", interval="5", a server that doesn't
// resolve) is an error; messages already sent to an earlier server stay
// sent.
//
// An enabled policy (the Sandbox option) refuses to send, before anything
// else.
func Syslog(p sandbox.Policy, value interface{}, kwargs map[string]interface{}) error {
	p = p.For(`returner="syslog" sends UDP packets`)
	if err := p.Check(); err != nil {
		return err
	}
	var servers []string
	switch s := kwargs["servers"].(type) {
	case string:
		if s != "" {
			servers = []string{s}
		}
	case []interface{}:
		for _, v := range s {
			str, ok := v.(string)
			if !ok {
				return fmt.Errorf("returner=\"syslog\": a server must be a string, not %s", output.PyTypeName(v))
			}
			servers = append(servers, str)
		}
	default:
		if !output.PythonFalsy(s) {
			return fmt.Errorf("returner=\"syslog\": servers must be a string or a list, not %s", output.PyTypeName(s))
		}
	}
	if len(servers) == 0 {
		return nil
	}
	port := 514
	if p, ok := kwargs["port"]; ok {
		n, err := pyInt(p)
		if err != nil {
			return fmt.Errorf("returner=\"syslog\": port: %w", err)
		}
		port = n
	}
	facility, facilityOK := 77, true
	if f, ok := kwargs["facility"]; ok {
		switch v := f.(type) {
		case int:
			facility = v
		case int64:
			facility = int(v)
		case bool:
			facility = 0
			if v {
				facility = 1
			}
		case string:
			facility, facilityOK = facilityNames[v]
		default:
			facilityOK = false
		}
	}
	var path []string
	switch p := kwargs["path"].(type) {
	case nil:
	case string:
		for _, s := range strings.Split(p, ".") {
			path = append(path, strings.TrimSpace(s))
		}
	case []interface{}:
		for _, v := range p {
			path = append(path, fmt.Sprint(v))
		}
	default:
		return fmt.Errorf("returner=\"syslog\": path must be a string, not %s", output.PyTypeName(p))
	}
	iterate := true
	if it, ok := kwargs["iterate"]; ok {
		iterate = !output.PythonFalsy(it)
	}
	interval := time.Millisecond
	if iv, ok := kwargs["interval"]; ok {
		var ms float64
		switch v := iv.(type) {
		case int:
			ms = float64(v)
		case int64:
			ms = float64(v)
		case float64:
			ms = v
		case bool:
			if v {
				ms = 1
			}
		default:
			return fmt.Errorf("returner=\"syslog\": interval must be a number of milliseconds, from the tag's body (Python TTP raises TypeError: unsupported operand type(s) for /: '%s' and 'int')", output.PyTypeName(iv))
		}
		if ms < 0 || math.IsNaN(ms) {
			return fmt.Errorf("returner=\"syslog\": interval must not be negative (Python TTP raises ValueError: sleep length must be non-negative)")
		}
		interval = time.Duration(ms * float64(time.Millisecond))
	}

	items, ok := value.([]interface{})
	if !ok {
		items = []interface{}{value}
	}
	prio := fmt.Sprintf("<%d>", facility<<3|6)
	for _, server := range servers {
		addr, err := resolveUDP(p, server, port)
		if err != nil {
			return fmt.Errorf("returner=\"syslog\": %w", err)
		}
		conn, err := p.ListenUDP("udp", nil)
		if err != nil {
			return fmt.Errorf("returner=\"syslog\": %w", err)
		}
		send := func(v interface{}) {
			time.Sleep(interval)
			if !facilityOK {
				return
			}
			msg, err := pyjson.DumpsOrdered(v, output.KeyOrderOf(kwargs).Func())
			if err != nil {
				return
			}
			_, _ = conn.WriteTo([]byte(prio+msg), addr)
		}
		for _, datum := range items {
			if output.PythonFalsy(datum) {
				continue
			}
			item, err := output.Traverse(datum, path, true)
			if err != nil || output.PythonFalsy(item) {
				continue
			}
			if list, ok := item.([]interface{}); ok && iterate {
				for _, i := range list {
					send(i)
				}
			} else {
				send(item)
			}
		}
		conn.Close()
	}
	return nil
}

// resolveUDP is the address Python's SysLogHandler sends to: the first of
// getaddrinfo's addresses for host (so "localhost" may be ::1), where
// net.ResolveUDPAddr would prefer an IPv4 one.
func resolveUDP(p sandbox.Policy, host string, port int) (*net.UDPAddr, error) {
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("port must be 0-65535")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, uint16(port))), nil
	}
	ips, err := p.LookupIPAddr(context.Background(), host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("getaddrinfo returns an empty list")
	}
	return &net.UDPAddr{IP: ips[0].IP, Port: port, Zone: ips[0].Zone}, nil
}

// intLiteral is the decimal literal Python's int(s) takes, after it strips
// whitespace (ASCII digits only).
var intLiteral = regexp.MustCompile(`^[+-]?[0-9]+(?:_[0-9]+)*$`)

// pyInt is Python's int(v) for a setting's value.
func pyInt(v interface{}) (int, error) {
	switch x := v.(type) {
	case int:
		return x, nil
	case int64:
		return int(x), nil
	case float64:
		return int(x), nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case string:
		// Python's int() takes a "_" between two digits only.
		s := strings.TrimSpace(x)
		if !intLiteral.MatchString(s) {
			return 0, fmt.Errorf("invalid literal for int() with base 10: '%s'", x)
		}
		n, err := strconv.Atoi(strings.ReplaceAll(s, "_", ""))
		if err != nil {
			return 0, fmt.Errorf("invalid literal for int() with base 10: '%s'", x)
		}
		return n, nil
	}
	return 0, fmt.Errorf("int() argument must be a string or a number, not '%s'", output.PyTypeName(v))
}
