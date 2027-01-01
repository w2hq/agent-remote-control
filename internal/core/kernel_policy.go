package core

import "slices"

const localDeviceDefaultPolicyMigration = "local-device-default-v1"

func policyAllows(policy any, name string) bool {
	switch name {
	case "guide", "notification_ack", "notify_status", "inbox_wait":
		return true
	}
	return policy == "all" || slices.Contains(arr(field(policy, "allowlist")), any(name))
}

func defaultPolicy() object {
	exposure := field(catalog()["toolExposure"], "tools")
	allowlist := []any{}
	for _, op := range arr(catalog()["ops"]) {
		name := text(op, "name")
		if slices.Contains(arr(field(field(exposure, name), "presets")), any("common")) {
			allowlist = append(allowlist, name)
		}
	}
	return object{"allowlist": allowlist}
}

func upgradeLegacyCommonDevicePolicy(policy any) (object, bool) {
	if policy == "all" {
		return nil, false
	}
	allow := arr(field(policy, "allowlist"))
	if allow == nil {
		return nil, false
	}
	current := make(map[string]bool, len(allow))
	for _, item := range allow {
		name, ok := item.(string)
		if !ok {
			return nil, false
		}
		current[name] = true
	}
	if current["devices"] || current["device"] {
		return nil, false
	}
	target := defaultPolicy()
	expected := make(map[string]bool, len(arr(target["allowlist"])))
	for _, item := range arr(target["allowlist"]) {
		name := str(item)
		if name == "devices" || name == "device" {
			continue
		}
		expected[name] = true
		if !current[name] {
			return nil, false
		}
	}
	if len(current) != len(expected) {
		return nil, false
	}
	return target, true
}
