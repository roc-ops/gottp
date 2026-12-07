package match

import "fmt"

// GeoipLookupNotPorted is why gottp doesn't run Python TTP's match
// function geoip_lookup: TTP looks the address up in a MaxMind GeoIP2
// database (with the geoip2 library), which gottp doesn't port yet (#698).
// The compiler warns with it, and the function fails the parse with it,
// rather than give a value TTP wouldn't (#427).
const GeoipLookupNotPorted = `match function "geoip_lookup" is not supported by gottp: Python TTP looks the address up in a MaxMind GeoIP2 database, which gottp doesn't port (#698)`

// geoipLookup is Python TTP's geoip_lookup, which gottp doesn't port: it
// fails the parse (GeoipLookupNotPorted). A custom match function of the
// name replaces it.
func geoipLookup(interface{}, []string, map[string]interface{}) (interface{}, error) {
	return nil, fmt.Errorf("%s: %w", GeoipLookupNotPorted, ErrNotPorted)
}
