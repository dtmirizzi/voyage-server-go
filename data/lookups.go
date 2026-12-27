package data

import (
	"strconv"
	"strings"
)

// GetString returns the string value of n, or "" if n is nil or holds no string.
// Ported from provider/DataTool.java:getString(Data).
func GetString(n *Node) string {
	return GetStringDefault(n, "")
}

// GetStringDefault returns the string value of n, or def if n is nil or holds
// no string.
// Ported from provider/DataTool.java:getString(Data, String).
func GetStringDefault(n *Node, def string) string {
	if n == nil || n.value == nil {
		return def
	}
	if s, ok := n.value.(string); ok {
		return s
	}
	return def
}

// GetStringPath returns the string at path under n, or "" if missing.
// Ported from provider/DataTool.java:getString(String, Data).
func GetStringPath(path string, n *Node) string {
	return GetStringPathDefault(path, n, "")
}

// GetStringPathDefault returns the string at path under n, or def if missing.
// Ported from provider/DataTool.java:getString(String, Data, String).
func GetStringPathDefault(path string, n *Node, def string) string {
	if n == nil {
		return def
	}
	return GetStringDefault(n.ChildByPath(path), def)
}

// GetDouble returns the float64 value of n, or 0 if n is nil or non-numeric.
// Ported from provider/DataTool.java:getDouble(Data).
func GetDouble(n *Node) float64 {
	return GetDoubleDefault(n, 0)
}

// GetDoubleDefault returns the float64 value of n, or def if n is nil or
// non-numeric.
func GetDoubleDefault(n *Node, def float64) float64 {
	if n == nil || n.value == nil {
		return def
	}
	switch v := n.value.(type) {
	case float64:
		return v
	case int64:
		return float64(v)
	default:
		return def
	}
}

// GetDoublePathDefault returns the float64 at path under n, or def if missing.
func GetDoublePathDefault(path string, n *Node, def float64) float64 {
	if n == nil {
		return def
	}
	return GetDoubleDefault(n.ChildByPath(path), def)
}

// GetFloat returns the float32 value of n, or 0 if n is nil or non-numeric.
//
// Note on Java parity: provider/DataTool.java:getFloat truncates floats to
// (float)(long)value when YamlConfig.server.USE_UNITPRICE_WITH_COMMA is true
// (matching OdinMS's historical comma-decimal XML NumberFormat quirk). Use
// GetFloatTruncated where that legacy map/foothold parity behavior is required.
//
// Ported from provider/DataTool.java:getFloat(Data).
func GetFloat(n *Node) float32 {
	return GetFloatDefault(n, 0)
}

// GetFloatDefault returns the float32 value of n, or def if n is nil or
// non-numeric.
func GetFloatDefault(n *Node, def float32) float32 {
	if n == nil || n.value == nil {
		return def
	}
	switch v := n.value.(type) {
	case float64:
		return float32(v)
	case int64:
		return float32(v)
	default:
		return def
	}
}

// GetFloatPathDefault returns the float32 at path under n, or def if missing.
func GetFloatPathDefault(path string, n *Node, def float32) float32 {
	if n == nil {
		return def
	}
	return GetFloatDefault(n.ChildByPath(path), def)
}

// GetFloatTruncated returns float32(int64(val)) for numeric nodes, matching
// provider/DataTool.java:getFloat when USE_UNITPRICE_WITH_COMMA is enabled.
func GetFloatTruncated(n *Node, def float32) float32 {
	if n == nil || n.value == nil {
		return def
	}
	switch v := n.value.(type) {
	case float64:
		return float32(int64(float32(v)))
	case int64:
		return float32(v)
	default:
		return def
	}
}

// GetInt returns the integer value of n, or 0 if n is nil or non-numeric.
// Ported from provider/DataTool.java:getInt(Data).
func GetInt(n *Node) int {
	return GetIntDefault(n, 0)
}

// GetIntDefault returns the integer value of n (parsing string nodes as base-10
// integers, matching Java's DataTool.getInt(Data, int)), or def if n is nil,
// non-numeric, or an unparseable string.
// Ported from provider/DataTool.java:getInt(Data, int).
func GetIntDefault(n *Node, def int) int {
	if n == nil || n.value == nil {
		return def
	}
	switch v := n.value.(type) {
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		parsed, err := strconv.Atoi(v)
		if err != nil {
			return def
		}
		return parsed
	default:
		return def
	}
}

// GetIntPath returns the integer at path under n, or 0 if missing.
// Ported from provider/DataTool.java:getInt(String, Data).
func GetIntPath(path string, n *Node) int {
	return GetIntPathDefault(path, n, 0)
}

// GetIntPathDefault returns the integer at path under n, or def if missing.
// Ported from provider/DataTool.java:getInt(String, Data, int).
func GetIntPathDefault(path string, n *Node, def int) int {
	if n == nil {
		return def
	}
	return GetIntDefault(n.ChildByPath(path), def)
}

// GetIntConvert parses n as an integer, stripping a trailing "%" on string
// nodes before parsing, and returning def if n is nil or not parseable.
// Ported from provider/DataTool.java:getIntConvert(Data, int).
func GetIntConvert(n *Node, def int) int {
	if n == nil {
		return def
	}
	if n.kind == TypeString {
		s := strings.TrimSuffix(GetString(n), "%")
		parsed, err := strconv.Atoi(s)
		if err != nil {
			return def
		}
		return parsed
	}
	return GetIntDefault(n, def)
}

// GetIntConvertPath parses the node at path under n as an integer (stripping a
// trailing "%" on string nodes), returning def if missing or not parseable.
// Ported from provider/DataTool.java:getIntConvert(String, Data, int).
func GetIntConvertPath(path string, n *Node, def int) int {
	if n == nil {
		return def
	}
	return GetIntConvert(n.ChildByPath(path), def)
}

// GetPoint returns the Point value of a TypeVector node, or Point{} if missing
// or not a vector.
// Ported from provider/DataTool.java:getPoint(Data).
func GetPoint(n *Node) Point {
	return GetPointDefault(n, Point{})
}

// GetPointDefault returns the Point value of a TypeVector node, or def if n is
// nil or not a vector.
func GetPointDefault(n *Node, def Point) Point {
	if n == nil || n.value == nil {
		return def
	}
	if pt, ok := n.value.(Point); ok {
		return pt
	}
	return def
}

// GetPointPath returns the Point at path under n, or Point{} if missing.
// Ported from provider/DataTool.java:getPoint(String, Data).
func GetPointPath(path string, n *Node) Point {
	return GetPointPathDefault(path, n, Point{})
}

// GetPointPathDefault returns the Point at path under n, or def if missing.
// Ported from provider/DataTool.java:getPoint(String, Data, Point).
func GetPointPathDefault(path string, n *Node, def Point) Point {
	if n == nil {
		return def
	}
	return GetPointDefault(n.ChildByPath(path), def)
}

// FullDataPath returns the slash-joined path from the root of the .img tree
// down to n (e.g. "EmotionEffect.img/oops/0/origin").
// Ported from provider/DataTool.java:getFullDataPath.
func FullDataPath(n *Node) string {
	if n == nil {
		return ""
	}
	var parts []string
	for cur := n; cur != nil; cur = cur.parent {
		parts = append(parts, cur.name)
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, "/")
}
