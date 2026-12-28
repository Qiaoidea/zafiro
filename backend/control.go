package main

import (
	"regexp"
	"slices"
	"strings"
)

var controls = map[string]string{
	"find_installed_apps": "按关键词查询已安装应用",
	"open":                "按包名启动应用",
	"screens":             "列出屏幕、创建或关闭本授权的虚拟屏",
	"screenshot":          "截取目标屏幕，可能包含私人信息",
	"screen_operation":    "读取界面、点击、滑动、输入和导航（可操作主屏）",
}

func init() {
	for name, label := range controls {
		catalog[name] = label
	}
}

var packageID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z0-9_]+)+$`)
var displayID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)

func controlSchema(tool string) fields {
	text := fields{"type": "string", "minLength": 1, "maxLength": 128}
	screen := fields{"type": "string", "pattern": displayID.String()}
	props := fields{"screen": screen}
	required := []string{"screen"}
	switch tool {
	case "find_installed_apps":
		props = fields{"query": text}
		required = []string{"query"}
	case "open":
		props["kind"] = fields{"type": "string", "enum": []string{"global"}}
		props["package_name"] = fields{"type": "string", "pattern": packageID.String()}
		required = append(required, "kind", "package_name")
	case "screens":
		props["operation"] = fields{"type": "string", "enum": []string{"list", "open", "close"}}
		props["kind"] = fields{"type": "string", "enum": []string{"virtual_display"}}
		required = []string{"operation"}
	case "screen_operation":
		props["operation"] = fields{"type": "string", "enum": []string{"read", "tap", "long_click", "swipe", "set_text", "key"}}
		required = append(required, "operation")
		for _, k := range []string{"x", "y", "start_x", "start_y", "end_x", "end_y"} {
			props[k] = fields{"type": "integer", "minimum": 0, "maximum": 32767}
		}
		props["code"] = fields{"type": "integer", "enum": []int{3, 4}}
		props["token"] = text
		props["text"] = fields{"type": "string", "maxLength": 1000}
	}
	return fields{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

func validControl(tool string, a fields) bool {
	str := func(k string) string { v, _ := a[k].(string); return v }
	coords := func(keys ...string) bool {
		for _, k := range keys {
			n, ok := a[k].(float64)
			if !ok || n < 0 || n > 32767 || float64(int(n)) != n {
				return false
			}
		}
		return true
	}
	screen := displayID.MatchString(str("screen"))
	op := str("operation")
	switch tool {
	case "find_installed_apps":
		return len(a) == 1 && strings.TrimSpace(str("query")) != "" && len([]rune(str("query"))) <= 128
	case "screens":
		return op == "list" && len(a) == 1 || op == "open" && len(a) == 2 && str("kind") == "virtual_display" || op == "close" && len(a) == 2 && screen && str("screen") != "phone"
	case "open":
		return screen && len(a) == 3 && str("kind") == "global" && len(str("package_name")) <= 255 && packageID.MatchString(str("package_name"))
	case "screenshot":
		return screen && len(a) == 1
	case "screen_operation":
		if !screen {
			return false
		}
		token := str("token") != "" && len(str("token")) <= 128
		switch op {
		case "read":
			return len(a) == 2
		case "tap", "long_click":
			return len(a) == 3 && token || len(a) == 4 && coords("x", "y")
		case "swipe":
			return len(a) == 6 && coords("start_x", "start_y", "end_x", "end_y")
		case "set_text":
			v, ok := a["text"].(string)
			return len(a) == 4 && token && ok && len([]rune(v)) <= 1000
		case "key":
			return len(a) == 3 && slices.Contains([]any{float64(3), float64(4)}, a["code"])
		}
	}
	return false
}
