package validate

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/message"
)

// resourceLocation 连接定义内的引用与资源位置；普通断言及引用有效性由 jsonschema-go 校验。
type resourceLocation struct {
	source         map[string]any // 完整节点供 URI/JSON Pointer 索引，包含草案忽略的同级声明。
	schema         map[string]any // 当前草案在此节点实际执行的断言与注解。
	path           string
	base           *url.URL
	ref            *resourceLocation
	dynamic        *resourceLocation
	dynamicLexical bool // $dynamicRef 未指向动态锚点时，与静态引用使用相同的环检查。
	resource       *message.Resource
	contains       bool // 是否能沿载荷子值或引用到达资源，不含未引用的声明。
	children       map[string]*resourceLocation
	patterns       []*regexp.Regexp
}

// compileResourceLocations 为已通过共享解析器的定义检查同位置静态引用环和资源路径，并合并重叠声明。
// 返回的关系只在此定义内有效；失败时不交付部分关系，普通断言不在此重复校验。
func compileResourceLocations(root map[string]any) (map[string]*resourceLocation, error) {
	// 1. 建立定义内的 URI 和锚点索引，解析各节点的引用。
	locations, anchors, err := indexResourceLocations(root)
	if err != nil {
		return nil, err
	}

	// 2. 筛出参与验证的节点，为这些节点编译资源注解与属性匹配模式。
	locations = resourceValidationLocations(locations["#"])
	for _, location := range locations {
		resource, found, err := resourceAt(location.schema)
		if err != nil {
			return nil, fmt.Errorf("schema %s: %w", location.path, err)
		}
		if found {
			location.resource, location.contains = &resource, true
		}
		for pattern := range schemaMap(location.schema, "patternProperties") {
			compiled, err := regexp.Compile(pattern)
			if err != nil {
				return nil, err
			}
			location.patterns = append(location.patterns, compiled)
		}
	}

	// 3. 检测同位置静态引用环，再按共享校验器的动态作用域传播资源可达性。
	states := make(map[*resourceLocation]bool)
	var checkCycle func(*resourceLocation) error
	checkCycle = func(location *resourceLocation) error {
		if location == nil {
			return nil
		}
		if active, seen := states[location]; seen {
			if active {
				return fmt.Errorf("schema %s: reference cycle at the same payload position", location.path)
			}
			return nil
		}
		states[location] = true
		targets := []*resourceLocation{location.ref}
		if location.dynamicLexical {
			targets = append(targets, location.dynamic)
		}
		for _, target := range targets {
			if err := checkCycle(target); err != nil {
				return err
			}
		}
		for suffix, child := range location.children {
			if samePayloadSchema(suffix) {
				if err := checkCycle(child); err != nil {
					return err
				}
			}
		}
		states[location] = false
		return nil
	}
	for _, location := range locations {
		if err := checkCycle(location); err != nil {
			return nil, err
		}
	}
	dynamicTargets := resourceDynamicTargets(locations, anchors)
	for changed := true; changed; {
		changed = false
		for _, location := range locations {
			if location.contains {
				continue
			}
			for suffix, child := range location.children {
				if !strings.HasPrefix(suffix, "/$defs/") && !strings.HasPrefix(suffix, "/definitions/") && child.contains {
					location.contains, changed = true, true
				}
			}
			for _, target := range append([]*resourceLocation{location.ref}, dynamicTargets[location]...) {
				if target != nil && target.contains {
					location.contains, changed = true, true
				}
			}
		}
	}

	// 4. 资源定位限制只作用通往资源的分支；普通分支保留解析器认可的语法。
	seen := make(map[string]bool)
	var check func(*resourceLocation, bool, bool) error
	check = func(location *resourceLocation, reachable, owned bool) error {
		key := fmt.Sprintf("%s/%t/%t", location.path, reachable, owned)
		if seen[key] {
			return nil
		}
		seen[key] = true
		if location.resource != nil && !reachable && !owned {
			return fmt.Errorf("schema %s: resource is not reachable through properties, items, prefixItems, additionalProperties or a local JSON Pointer", location.path)
		}
		if location.contains {
			if slices.ContainsFunc(dynamicTargets[location], func(target *resourceLocation) bool { return target.contains }) {
				return fmt.Errorf("schema %s: dynamic references are unsupported on resource paths", location.path)
			}
			if id, _ := location.schema["$id"].(string); id != "" && location.path != "#" {
				return fmt.Errorf("schema %s: nested schema IDs are unsupported on resource paths", location.path)
			}
			if location.ref != nil && location.ref.contains {
				ref, _ := location.schema["$ref"].(string)
				if _, _, err := resourcePointer(root, ref); err != nil {
					return fmt.Errorf("schema %s: %w", location.path, err)
				}
			}
		}
		owned = owned || location.resource != nil
		for _, keyword := range []string{"oneOf", "anyOf", "allOf"} {
			if _, exists := location.schema[keyword]; exists && !owned {
				return fmt.Errorf("definition schema %s contains %s outside a resource node", location.path, keyword)
			}
		}
		if location.ref != nil {
			if err := check(location.ref, reachable, owned); err != nil {
				return err
			}
		}
		for suffix, child := range location.children {
			declaration := strings.HasPrefix(suffix, "/$defs/") || strings.HasPrefix(suffix, "/definitions/")
			if err := check(child, declaration || reachable && resourcePayloadChild(suffix), owned); err != nil {
				return err
			}
		}
		return nil
	}
	if err := check(locations["#"], true, false); err != nil {
		return nil, err
	}
	if err := checkResourceGroups([]*resourceLocation{locations["#"]}, "#", make(map[string]bool)); err != nil {
		return nil, err
	}
	return locations, nil
}

// indexResourceLocations 建立同一定义内的路径和锚点索引，并连接各节点引用。
func indexResourceLocations(root map[string]any) (locations, anchors map[string]*resourceLocation, err error) {
	// 1. 记录解析器已认可的定义内 URI 身份与锚点，不加载外部定义。
	locations = make(map[string]*resourceLocation)
	identifiers := make(map[string]*resourceLocation)
	anchors = make(map[string]*resourceLocation)
	draft7, _ := root["$schema"].(string)
	legacy := strings.Contains(draft7, "draft-07")
	var collect func(map[string]any, string, *url.URL) (*resourceLocation, error)
	collect = func(schema map[string]any, path string, base *url.URL) (*resourceLocation, error) {
		ref, _ := schema["$ref"].(string)
		referenceOnly := legacy && ref != ""
		effective := schema
		if referenceOnly {
			effective = map[string]any{"$ref": ref}
		}
		location := &resourceLocation{source: schema, schema: effective, path: path, base: base, children: make(map[string]*resourceLocation)}
		locations[path] = location
		if path == "#" {
			identifiers[base.String()] = location
		}
		id, _ := schema["$id"].(string)
		if id != "" && (!legacy || ref == "") {
			parsed, err := url.Parse(id)
			if err != nil {
				return nil, err
			}
			if legacy && parsed.Fragment != "" {
				anchors[base.String()+"#"+strings.TrimPrefix(id, "#")] = location
			} else {
				location.base = base.ResolveReference(parsed)
				identifiers[location.base.String()] = location
			}
		}
		if !legacy {
			for _, keyword := range []string{"$anchor", "$dynamicAnchor"} {
				if anchor, _ := schema[keyword].(string); anchor != "" {
					anchors[location.base.String()+"#"+anchor] = location
				}
			}
		}
		// Draft 7 下与 $ref 同级的子 Schema 仍按路径登记，供显式引用。
		for suffix, child := range resourceSchemaChildren(schema) {
			next, err := collect(child, path+suffix, location.base)
			if err != nil {
				return nil, err
			}
			if !referenceOnly {
				location.children[suffix] = next
			}
		}
		return location, nil
	}
	if _, err := collect(root, "#", &url.URL{}); err != nil {
		return nil, nil, err
	}

	// 2. URI 索引完整后再解析引用；动态引用同时记录是否按静态引用检查环。
	for _, location := range locations {
		for _, entry := range []struct {
			keyword string
			target  **resourceLocation
		}{{"$ref", &location.ref}, {"$dynamicRef", &location.dynamic}} {
			ref, _ := location.schema[entry.keyword].(string)
			if ref == "" {
				continue
			}
			parsed, err := url.Parse(ref)
			if err != nil {
				return nil, nil, err
			}
			resolved := location.base.ResolveReference(parsed)
			fragment := resolved.Fragment
			resolved.Fragment, resolved.RawFragment = "", ""
			base := identifiers[resolved.String()]
			if fragment != "" && !strings.HasPrefix(fragment, "/") {
				*entry.target = anchors[resolved.String()+"#"+fragment]
			} else {
				pointer := "#"
				if fragment != "" {
					pointer = (&url.URL{Fragment: fragment}).String()
				}
				_, path, err := resourcePointer(base.source, pointer)
				if err != nil {
					return nil, nil, err
				}
				*entry.target = locations[base.path+strings.TrimPrefix(path, "#")]
			}
			if entry.keyword == "$dynamicRef" {
				anchor := ""
				if *entry.target != nil {
					anchor, _ = (*entry.target).schema["$dynamicAnchor"].(string)
				}
				location.dynamicLexical = fragment == "" || strings.HasPrefix(fragment, "/") || anchor != fragment
			}
		}
	}
	return locations, anchors, nil
}

// resourceValidationLocations 保留有效引用和未被忽略的子声明，供环检查、资源编译及遍历共用。
// 完整 URI 已在筛选前解析；显式引用能重新进入被 Draft7 同级规则隔断的节点。
func resourceValidationLocations(root *resourceLocation) map[string]*resourceLocation {
	locations := make(map[string]*resourceLocation)
	var add func(*resourceLocation)
	add = func(location *resourceLocation) {
		if location == nil || locations[location.path] != nil {
			return
		}
		locations[location.path] = location
		add(location.ref)
		add(location.dynamic)
		for _, child := range location.children {
			add(child)
		}
	}
	add(root)
	return locations
}

// resourceDynamicTargets 汇集根校验路径上的动态目标，让资源可达性包含实际重绑定。
// 每条路径保留最外层基址的同名动态锚点；结果只参与编译期检查，不改写定义或执行资源访问。
func resourceDynamicTargets(locations, anchors map[string]*resourceLocation) map[*resourceLocation][]*resourceLocation {
	// 1. 按基址登记动态锚点；非动态引用继续使用已解析的词法目标。
	byBase := make(map[string]map[string]*resourceLocation)
	for _, target := range anchors {
		if name, _ := target.schema["$dynamicAnchor"].(string); name != "" {
			base := target.base.String()
			if byBase[base] == nil {
				byBase[base] = make(map[string]*resourceLocation)
			}
			byBase[base][name] = target
		}
	}

	targets := make(map[*resourceLocation][]*resourceLocation)
	for _, location := range locations {
		if location.dynamicLexical && location.dynamic != nil {
			targets[location] = []*resourceLocation{location.dynamic}
		}
	}

	// 2. 沿引用和可能校验的子值进入作用域；位置与外层绑定共同标识状态，终止递归。
	seen := make(map[string]bool)
	var walk func(*resourceLocation, map[string]*resourceLocation)
	walk = func(location *resourceLocation, outer map[string]*resourceLocation) {
		if location == nil {
			return
		}

		bindings := maps.Clone(outer)
		for name, target := range byBase[location.base.String()] {
			if _, bound := bindings[name]; !bound {
				bindings[name] = target
			}
		}

		parts := []string{strconv.Quote(location.path)}
		for name, target := range bindings {
			parts = append(parts, strconv.Quote(name)+":"+strconv.Quote(target.path))
		}
		slices.Sort(parts[1:])
		key := strings.Join(parts, "\x00")
		if seen[key] {
			return
		}
		seen[key] = true

		walk(location.ref, bindings)
		if location.dynamic != nil {
			target := location.dynamic
			if !location.dynamicLexical {
				name, _ := target.schema["$dynamicAnchor"].(string)
				target = bindings[name]
			}

			// 缺少作用域锚点时，共享校验器会报告 missing dynamic anchor，此处没有选中的目标。
			if target != nil {
				if !slices.Contains(targets[location], target) {
					targets[location] = append(targets[location], target)
				}
				walk(target, bindings)
			}
		}

		// 声明和内容注解不进入校验栈；引用命中的声明通过上面的引用边进入。
		for suffix, child := range location.children {
			if !strings.HasPrefix(suffix, "/$defs/") && !strings.HasPrefix(suffix, "/definitions/") && suffix != "/contentSchema" {
				walk(child, bindings)
			}
		}
	}
	walk(locations["#"], make(map[string]*resourceLocation))
	return targets
}

// schemaMap 读取 Schema 的具名子定义；不存在时返回 nil。
func schemaMap(schema map[string]any, keyword string) map[string]any {
	children, _ := schema[keyword].(map[string]any)
	return children
}

// resourceSchemaChildren 只枚举 Schema 子节点，布尔节点没有引用或资源注解。
func resourceSchemaChildren(schema map[string]any) map[string]map[string]any {
	children := make(map[string]map[string]any)
	for _, keyword := range []string{"properties", "$defs", "definitions", "patternProperties", "dependentSchemas", "dependencies"} {
		for name, value := range schemaMap(schema, keyword) {
			if child, ok := value.(map[string]any); ok {
				children["/"+keyword+"/"+schemaPointerPart(name)] = child
			}
		}
	}
	for _, keyword := range []string{"items", "prefixItems", "additionalProperties", "additionalItems", "not", "if", "then", "else", "contains", "propertyNames", "unevaluatedItems", "unevaluatedProperties", "contentSchema", "oneOf", "anyOf", "allOf"} {
		switch value := schema[keyword].(type) {
		case map[string]any:
			children["/"+keyword] = value
		case []any:
			for index, value := range value {
				if child, ok := value.(map[string]any); ok {
					children["/"+keyword+"/"+strconv.Itoa(index)] = child
				}
			}
		}
	}
	return children
}

// samePayloadSchema 识别校验时仍处理当前载荷的逻辑边；properties/items 等子值边不在此列。
func samePayloadSchema(suffix string) bool {
	keyword := strings.Split(suffix[1:], "/")[0]
	return slices.Contains([]string{"not", "if", "then", "else", "oneOf", "anyOf", "allOf", "dependentSchemas", "dependencies"}, keyword)
}

// resourcePayloadChild 识别资源定位支持的载荷下降位置。
func resourcePayloadChild(suffix string) bool {
	return strings.HasPrefix(suffix, "/properties/") || strings.HasPrefix(suffix, "/prefixItems/") || suffix == "/items" || suffix == "/additionalProperties"
}

// resourceGroup 合并同一载荷位置的静态引用，忽略不含资源的普通分支并稳定排序。
func resourceGroup(locations []*resourceLocation) []*resourceLocation {
	seen := make(map[*resourceLocation]bool)
	var group []*resourceLocation
	var add func(*resourceLocation)
	add = func(location *resourceLocation) {
		if location == nil || !location.contains || seen[location] {
			return
		}
		seen[location] = true
		group = append(group, location)
		add(location.ref)
	}
	for _, location := range locations {
		add(location)
	}
	slices.SortFunc(group, func(a, b *resourceLocation) int { return strings.Compare(a.path, b.path) })
	return group
}

// resourceProperties 按属性存在性选择各个同位置声明；布尔属性和匹配的 patternProperties 排除 additionalProperties。
func resourceProperties(group []*resourceLocation, name string) []*resourceLocation {
	var children []*resourceLocation
	for _, location := range group {
		if _, exists := schemaMap(location.schema, "properties")[name]; exists {
			children = append(children, location.children["/properties/"+schemaPointerPart(name)])
			continue
		}
		matched := slices.ContainsFunc(location.patterns, func(pattern *regexp.Regexp) bool { return pattern.MatchString(name) })
		if !matched {
			children = append(children, location.children["/additionalProperties"])
		}
	}
	return children
}

// resourceItems 按各声明的前缀长度选择 prefixItems 或余下元素的 items。
func resourceItems(group []*resourceLocation, index int) []*resourceLocation {
	var children []*resourceLocation
	for _, location := range group {
		prefix, _ := location.schema["prefixItems"].([]any)
		child := location.children["/items"]
		if index < len(prefix) {
			child = location.children["/prefixItems/"+strconv.Itoa(index)]
		}
		children = append(children, child)
	}
	return children
}

// checkResourceGroups 在有限的声明组合中检查同位置类型冲突，载荷下降递归按组合去重。
func checkResourceGroups(locations []*resourceLocation, path string, seen map[string]bool) error {
	// 1. 合并同位置声明并检查资源类型，载荷下降递归按已访问组合终止重复检查。
	group := resourceGroup(locations)
	paths := make([]string, 0, len(group))
	var resource *message.Resource
	var origin string
	for _, location := range group {
		paths = append(paths, strconv.Quote(location.path))
		if location.resource != nil {
			if resource != nil && *resource != *location.resource {
				return fmt.Errorf("payload %s: conflicting resources at schemas %s and %s", path, origin, location.path)
			}
			resource, origin = location.resource, location.path
		}
	}
	key := strings.Join(paths, "\x00")
	if len(group) == 0 || seen[key] {
		return nil
	}
	seen[key] = true

	// 2. 资源节点独占内部交接；普通容器按属性、额外字段及数组位置继续检查。
	if resource != nil {
		for _, location := range group {
			if location.resource != nil {
				continue
			}
			for suffix, child := range location.children {
				if resourcePayloadChild(suffix) && child.contains {
					return fmt.Errorf("payload %s: resource at schema %s overlaps nested resources at schema %s", path, origin, child.path)
				}
			}
		}
		return nil
	}
	names := make(map[string]bool)
	var additional []*resourceLocation
	prefixLength := 0
	for _, location := range group {
		for name := range schemaMap(location.schema, "properties") {
			names[name] = true
		}
		additional = append(additional, location.children["/additionalProperties"])
		prefix, _ := location.schema["prefixItems"].([]any)
		prefixLength = max(prefixLength, len(prefix))
	}
	for name := range names {
		if err := checkResourceGroups(resourceProperties(group, name), path+"/"+schemaPointerPart(name), seen); err != nil {
			return err
		}
	}
	if err := checkResourceGroups(additional, path+"/*", seen); err != nil {
		return err
	}
	for index := 0; index <= prefixLength; index++ {
		if err := checkResourceGroups(resourceItems(group, index), path+"/"+strconv.Itoa(index), seen); err != nil {
			return err
		}
	}
	return nil
}
