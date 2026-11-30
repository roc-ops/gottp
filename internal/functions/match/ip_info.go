package match

// ipInfo is TTP's ip_info(data, *args): see pyIPInfo.
func ipInfo(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
	return pyIPInfo(value, strArgs(args))
}
