package pymethod

import (
	"errors"
	"fmt"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pyipaddr"
)

// ErrNotPorted is the error for a Python method or attribute gottp can't
// do as Python does; it fails the parse rather than give another result.
var ErrNotPorted = errors.New("not ported from TTP")

// The ipaddress classes (package pyipaddr): to_ip and to_net return their
// objects, and a later function reads their attributes (#324).
var (
	ipAddressType   = &pyType{name: "IPv4Address"}
	ipInterfaceType = &pyType{name: "IPv4Interface"}
	ipNetworkType   = &pyType{name: "IPv4Network"}
)

// ipAttr is a data attribute of the ipaddress classes.
func ipAttr(name string) method {
	return method{attr: true, fn: func(self interface{}, _ *args) (interface{}, error) {
		v, found, err := pyipaddr.Attr(self.(pyipaddr.Value), name)
		if err != nil {
			return nil, raise(err.Type, "%s", err.Msg)
		}
		if !found {
			return nil, raise("AttributeError", "'%s' object has no attribute '%s'", self.(pyipaddr.Value).PyType(), name)
		}
		return v, nil
	}}
}

var supernetSig = call.Signature{Params: []string{"prefixlen_diff", "new_prefix"}, Defaults: []interface{}{1, nil}}

// ipSupernet is _BaseNetwork.supernet(prefixlen_diff=1, new_prefix=None).
func ipSupernet(self interface{}, a *args) (interface{}, error) {
	n, ok := self.(pyipaddr.Network)
	if !ok {
		return nil, raise("AttributeError", "'%s' object has no attribute 'supernet'", self.(pyipaddr.Value).PyType())
	}
	bound, _, err := supernetSig.Bind("_BaseNetwork.supernet", a.pos, a.kw)
	if err != nil {
		return nil, raise("TypeError", "%s", err.Error())
	}
	diff, ok := intArg(bound["prefixlen_diff"])
	if !ok {
		return nil, raise("TypeError", "unsupported operand type(s) for -: 'int' and '%s'", typeName(bound["prefixlen_diff"]))
	}
	newPrefix := -1
	if p := bound["new_prefix"]; p != nil {
		np, ok := intArg(p)
		if !ok {
			return nil, raise("TypeError", "'>' not supported between instances of '%s' and 'int'", typeName(p))
		}
		if np < 0 {
			return nil, fmt.Errorf("%s.supernet(new_prefix=%d): a negative prefix: %w", n.PyType(), np, ErrNotPorted)
		}
		newPrefix = np
	}
	out, perr := n.Supernet(diff, newPrefix)
	if perr != nil {
		return nil, raise(perr.Type, "%s", perr.Msg)
	}
	return out, nil
}

// intArg reads an int argument (a bool is an int).
func intArg(v interface{}) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// ipNotPorted is a name of pyipaddr.NotPorted: packed is an address's and
// an interface's, the others a network's; any other class raises
// AttributeError, which TTP catches.
func ipNotPorted(name string) method {
	return method{fn: func(self interface{}, _ *args) (interface{}, error) {
		v := self.(pyipaddr.Value)
		_, isNet := v.(pyipaddr.Network)
		if (name == "packed") == isNet {
			return nil, raise("AttributeError", "'%s' object has no attribute '%s'", v.PyType(), name)
		}
		return nil, fmt.Errorf("%s.%s: gottp doesn't port this ipaddress attribute or method: %w", v.PyType(), name, ErrNotPorted)
	}}
}

// initIPTypes fills the ipaddress classes' tables; pymethod.go's init
// calls it once namesByType exists.
func initIPTypes() {
	t := make(table)
	for _, n := range pyipaddr.AttrNames {
		t[n] = ipAttr(n)
	}
	t["supernet"] = method{fn: ipSupernet}
	for _, n := range pyipaddr.NotPorted {
		t[n] = ipNotPorted(n)
	}
	// One table for the three classes: an attribute a class lacks raises
	// AttributeError (Attr reports it), which TTP catches.
	ipAddressType.methods = t
	ipInterfaceType.methods = t
	ipNetworkType.methods = t
	for n := range t {
		if namesByType[n] != "" {
			namesByType[n] += ", "
		}
		namesByType[n] += "ipaddress object"
	}
}

// ipType returns the pyType of an ipaddress object.
func ipType(v pyipaddr.Value) *pyType {
	switch v.(type) {
	case pyipaddr.Address:
		return ipAddressType
	case pyipaddr.Interface:
		return ipInterfaceType
	}
	return ipNetworkType
}
