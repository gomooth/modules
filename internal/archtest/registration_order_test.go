// 登记区字典序守护：带前插锚的登记区条目一律字典序——新条目按序插入正确位置
// （锚仍是区段末尾标记，条目一律在锚上方；约定见 .claude/rules/coding-standard.md
// 「注释约定」）。守护面：
//
//   - modules/*/module.go：面（RegisterRoutes，键=路由挂载目标）/任务（RegisterJob，
//     键=Name）/命令（RegisterCommand，键=Name）/消费者（RegisterConsumer，键=Topic+处理器，
//     处理器取 Handle 或原生 Handler 字段——同 Topic 异处理器扇出合法，同 Topic 同处理器
//     才是重复）
//   - modules/*/internal/core/topics.go 词汇表（const Topic*）与 producer.go
//     发送函数（func Publish*），键=标识符
//   - modules/*/migrate.go 具名迁移 slice，键=迁移名（序号制名字典序=执行序，
//     与「登记顺序即执行顺序」语义相容）
//
// 锚缺席的文件/区不在守护面（手写模块按需保留锚，先例 account 仅命令区带锚；
// 基线迁移为 map 字面量本无序，不在守护面）。乱序、重复键、锚后再现条目、键提取
// 失配（条目形态漂移——宁红勿盲）即红。
package archtest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"server-api/testhelper"
)

// regArea 登记区定义：anchor 锚行 trimmed 前缀（行级匹配，与 mooth 锚查找同
// 口径，兼容行尾补注）；entryRe 条目识别（块内命中即本区条目）；keyFn 排序键
// 提取（false=条目形态漂移，守护红）。
type regArea struct {
	name    string
	anchor  string
	entryRe *regexp.Regexp
	keyFn   func(chunk string) (string, bool)
}

var (
	reJobName    = regexp.MustCompile(`Name:\s*"([^"]+)"`)
	reConsTopic  = regexp.MustCompile(`Topic:\s*([\w.]+)`)
	reConsHandle = regexp.MustCompile(`(?m)(?:Handle|Handler):\s*([^,\n}]+?)(?:\s*//[^\n]*)?\s*(?:,|\}|$)`)
	reConstName  = regexp.MustCompile(`const\s+(Topic\w+)`)
	reFuncName   = regexp.MustCompile(`func\s+(Publish\w+)\(`)
	// reRoutesCall 面登记调用整体（非贪婪止于首个右括号——实参无嵌套括号）。
	reRoutesCall = regexp.MustCompile(`(?s)registry\.RegisterRoutes\((.*?)\)`)
	// reMigrationName 迁移名（一迁移块恰一 Name 字段，匹配序=登记序）；
	// 锚定行首（键名顶格缩进任意）——字面值或注释含 Name: 字样的行不误配。
	reMigrationName = regexp.MustCompile(`(?m)^[ \t]*Name:[ \t]*"([^"]+)"`)
)

// firstGroup 正则首捕获组提取（无命中 ok=false）。
func firstGroup(re *regexp.Regexp, s string) (string, bool) {
	if m := re.FindStringSubmatch(s); m != nil {
		return m[1], true
	}
	return "", false
}

// routesKeyFn 面登记键=路由挂载目标（RegisterRoutes 第二实参，如 userapi.Register
// / AdminAPIRegister）——面名即挂载目标；端口常量不作键（同端口可挂多面）。
// 键为空（尾逗号等形态）按提取失配处理——宁红勿盲。
func routesKeyFn(chunk string) (string, bool) {
	m := reRoutesCall.FindStringSubmatch(chunk)
	if m == nil {
		return "", false
	}
	i := strings.LastIndex(m[1], ",")
	if i < 0 {
		return "", false
	}
	key := strings.TrimSpace(m[1][i+1:])
	if key == "" {
		return "", false
	}
	return key, true
}

// consumerKeyFn 消费者登记键=Topic 引用 + 换行 + 处理器表达式——处理器取 Handle 或
// 原生 Handler 字段（注册表二选一）；同 Topic 异处理器（扇出）是合法形态不判重复，
// 同 Topic 同处理器才是重复；Topic 或处理器任一缺失按提取失配（宁红勿盲）。
// 提取与 mooth anchor 排序键同口径：多行尾逗号、单行、行尾注释三种形态都取表达式本体。
func consumerKeyFn(chunk string) (string, bool) {
	topic, ok := firstGroup(reConsTopic, chunk)
	if !ok {
		return "", false
	}
	handle, ok := firstGroup(reConsHandle, chunk)
	if !ok || handle == "" {
		return "", false
	}
	return topic + "\n" + handle, true
}

// moduleAreas module.go 四登记区（canonical 顺序仅用于遍历，判定不看锚相对序）。
var moduleAreas = []regArea{
	{"面登记区", "// NOTE: 新面登记加在此处之前", reRoutesCall, routesKeyFn},
	{"任务登记区", "// NOTE: 新任务登记加在此处之前", regexp.MustCompile(`registry\.RegisterJob\(`), func(c string) (string, bool) { return firstGroup(reJobName, c) }},
	{"命令登记区", "// NOTE: 新命令登记加在此处之前", regexp.MustCompile(`registry\.RegisterCommand\(`), func(c string) (string, bool) { return firstGroup(reJobName, c) }},
	{"消费者登记区", "// NOTE: 新消费者登记加在此处之前", regexp.MustCompile(`registry\.RegisterConsumer\(`), consumerKeyFn},
}

var (
	areaTopics     = regArea{"词汇表区", "// NOTE: 新 topic 常量加在此处之前", regexp.MustCompile(`const\s+Topic\w+`), func(c string) (string, bool) { return firstGroup(reConstName, c) }}
	areaProducer   = regArea{"发送函数区", "// NOTE: 新发送函数加在此处之前", regexp.MustCompile(`func\s+Publish\w+\(`), func(c string) (string, bool) { return firstGroup(reFuncName, c) }}
	areaMigrations = regArea{"具名迁移区", "// NOTE: 新迁移在此登记", reMigrationName, func(c string) (string, bool) { return firstGroup(reMigrationName, c) }}
)

// moduleRegisterStartRe module.go Register 函数体起始行。
var moduleRegisterStartRe = regexp.MustCompile(`^func \(m \*module\) Register\(\) \{$`)

// migrationSliceOpenRe 具名迁移 slice 字面量起始。
var migrationSliceOpenRe = regexp.MustCompile(`\[\]registry\.Migration\{`)

// regEntry 登记条目：键 + 起始行（1 基，违规定位用）。
type regEntry struct {
	key    string
	lineNo int
}

// indexMatch 首个命中正则的行号（0 基；-1 无命中）。
func indexMatch(lines []string, re *regexp.Regexp) int {
	for i, line := range lines {
		if re.MatchString(line) {
			return i
		}
	}
	return -1
}

// indexAnchorRange [start,end) 行区间内首个 trimmed 前缀命中锚的行号（0 基；
// -1 无命中）——前缀兼容行尾补注（先例 migrate.go 锚带括注）。
func indexAnchorRange(lines []string, anchor string, start, end int) int {
	for i := start; i < end; i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), anchor) {
			return i
		}
	}
	return -1
}

// registerBodyEnd Register 函数体收尾行（首个顶格 "}" 行——列 0 原样匹配，
// 不做 trim：闭包体内的裸 "}" 行经 trim 后同形，误命中会截断函数体；无则文件末行）。
func registerBodyEnd(lines []string, regStart int) int {
	for i := regStart + 1; i < len(lines); i++ {
		if lines[i] == "}" {
			return i
		}
	}
	return len(lines) - 1
}

// chunkEntries [start,end) 行区间按空行切块的条目收集：块命中 entryRe 即条目，
// 键取 keyFn（行号取块首行，1 基）。条目注释紧贴登记调用、与调用同块，键序
// 判定只看登记调用本身。键提取失配（形态漂移）计违规。
func chunkEntries(file string, lines []string, start, end int, area regArea) ([]regEntry, []string) {
	var entries []regEntry
	var vs []string
	for i := start; i < end; {
		if strings.TrimSpace(lines[i]) == "" {
			i++
			continue
		}
		j := i
		for j < end && strings.TrimSpace(lines[j]) != "" {
			j++
		}
		chunk := strings.Join(lines[i:j], "\n")
		if area.entryRe.MatchString(chunk) {
			key, ok := area.keyFn(chunk)
			if !ok {
				vs = append(vs, fmt.Sprintf(
					"%s %s 条目键提取失配（行 %d，条目形态漂移——键定义与实际形态须同步）",
					file, area.name, i+1))
			} else {
				entries = append(entries, regEntry{key: key, lineNo: i + 1})
			}
		}
		i = j
	}
	return entries, vs
}

// matchEntries [start,end) 区间内正则逐匹配的条目收集（每匹配一条目，键=首捕获
// 组，行号 1 基）。具名迁移块之间无空行、不适用空行切块：一迁移块恰一 Name，
// 匹配序即登记序。
func matchEntries(lines []string, start, end int, re *regexp.Regexp) []regEntry {
	text := strings.Join(lines[start:end], "\n")
	locs := re.FindAllStringSubmatchIndex(text, -1)
	entries := make([]regEntry, 0, len(locs))
	for _, loc := range locs {
		entries = append(entries, regEntry{
			key:    text[loc[2]:loc[3]],
			lineNo: start + strings.Count(text[:loc[0]], "\n") + 1,
		})
	}
	return entries
}

// sortedViolations 字典序 + 唯一性校验：相邻等键先报首对重复（两行号），再报首对
// 乱序（键 + 行号）。严格小于看不见相邻等键——重复键正是它的盲区，须先判等。
func sortedViolations(file, areaName string, entries []regEntry) []string {
	for i := 1; i < len(entries); i++ {
		if entries[i].key == entries[i-1].key {
			return []string{fmt.Sprintf(
				"%s %s 重复登记：%q（行 %d 与行 %d）——登记区条目键唯一，重复登记请删除其一",
				file, areaName, entries[i].key, entries[i-1].lineNo, entries[i].lineNo)}
		}
		if entries[i].key < entries[i-1].key {
			return []string{fmt.Sprintf(
				"%s %s 乱序：%q（行 %d）不得排在 %q（行 %d）之前——登记区条目按字典序排列，新条目按序插入正确位置",
				file, areaName, entries[i].key, entries[i].lineNo, entries[i-1].key, entries[i-1].lineNo)}
		}
	}
	return nil
}

// anchorBelowViolations 锚后再现条目违规（锚是区段末尾标记，条目一律在锚上方）。
func anchorBelowViolations(file, areaName string, below []regEntry) []string {
	vs := make([]string, 0, len(below))
	for _, e := range below {
		vs = append(vs, fmt.Sprintf(
			"%s %s 锚后再现条目 %q（行 %d）——锚是区段末尾标记，条目一律在锚上方按字典序排列",
			file, areaName, e.key, e.lineNo))
	}
	return vs
}

// checkModuleRegisterAreas module.go 四登记区检查：本区条目须全部在本区锚上方
// （骨架条目整体先于锚块与 add-* 锚前插入两种积累形态均合法——判定只看「各自
// 锚上方」）且字典序。锚缺席的区不在守护面。
func checkModuleRegisterAreas(file string, lines []string) ([]string, int) {
	regStart := indexMatch(lines, moduleRegisterStartRe)
	if regStart < 0 {
		return nil, 0
	}
	regEnd := registerBodyEnd(lines, regStart)

	var vs []string
	total := 0
	for _, area := range moduleAreas {
		anchorIdx := indexAnchorRange(lines, area.anchor, regStart, regEnd)
		if anchorIdx < 0 {
			continue
		}
		entries, extractVs := chunkEntries(file, lines, regStart+1, regEnd, area)
		total += len(entries)
		vs = append(vs, extractVs...)
		var above []regEntry
		for _, e := range entries {
			if e.lineNo <= anchorIdx { // 锚行 1 基即 anchorIdx+1，条目行号更小=在锚上方
				above = append(above, e)
				continue
			}
			vs = append(vs, anchorBelowViolations(file, area.name, []regEntry{e})...)
		}
		vs = append(vs, sortedViolations(file, area.name, above)...)
	}
	return vs, total
}

// checkCoreAreaLines topics.go/producer.go 单区检查（文件全行为界）：条目须在
// 锚上方且字典序；锚缺席不在守护面（手写文件兜底形态）。
func checkCoreAreaLines(file string, lines []string, area regArea) ([]string, int) {
	anchorIdx := indexAnchorRange(lines, area.anchor, 0, len(lines))
	if anchorIdx < 0 {
		return nil, 0
	}
	entries, vs := chunkEntries(file, lines, 0, len(lines), area)
	var above []regEntry
	for _, e := range entries {
		if e.lineNo <= anchorIdx {
			above = append(above, e)
			continue
		}
		vs = append(vs, anchorBelowViolations(file, area.name, []regEntry{e})...)
	}
	vs = append(vs, sortedViolations(file, area.name, above)...)
	return vs, len(entries)
}

// checkMigrateLines 具名迁移区检查：slice 字面量内、锚上方的迁移按迁移名字典序
// （序号制名字典序=执行序，「登记顺序即执行顺序」语义不受影响）；锚与字面量
// 收尾之间不得再现迁移。锚或 slice 字面量缺席不在守护面（基线 map 形态本无序）。
func checkMigrateLines(file string, lines []string) ([]string, int) {
	anchorIdx := indexAnchorRange(lines, areaMigrations.anchor, 0, len(lines))
	if anchorIdx < 0 {
		return nil, 0
	}
	openIdx := indexMatch(lines, migrationSliceOpenRe)
	if openIdx < 0 || openIdx >= anchorIdx {
		return nil, 0
	}
	closeIdx := len(lines)
	for i := anchorIdx + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "} {" {
			closeIdx = i
			break
		}
	}
	var above, below []regEntry
	for _, e := range matchEntries(lines, openIdx+1, closeIdx, reMigrationName) {
		if e.lineNo <= anchorIdx {
			above = append(above, e)
			continue
		}
		below = append(below, e)
	}
	vs := anchorBelowViolations(file, areaMigrations.name, below)
	vs = append(vs, sortedViolations(file, areaMigrations.name, above)...)
	return vs, len(above) + len(below)
}

// TestRegistrationOrder 登记区字典序全量巡检（真实仓）。
func TestRegistrationOrder(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}
	mods, err := filepath.Glob(filepath.Join(root, "modules", "*"))
	if err != nil {
		t.Fatalf("glob modules failed: %v", err)
	}

	var vs []string
	modules, moduleEntries, topicEntries, producerEntries, migrationCount := 0, 0, 0, 0, 0
	for _, mod := range mods {
		st, err := os.Stat(mod)
		if err != nil || !st.IsDir() {
			continue
		}
		modules++
		name, err := filepath.Rel(root, mod)
		if err != nil {
			name = mod
		}

		if lines, ok := readGoLines(t, filepath.Join(mod, "module.go")); ok {
			v, n := checkModuleRegisterAreas(name+"/module.go", lines)
			moduleEntries += n
			vs = append(vs, v...)
		}
		if lines, ok := readGoLines(t, filepath.Join(mod, "internal", "core", "topics.go")); ok {
			v, n := checkCoreAreaLines(name+"/internal/core/topics.go", lines, areaTopics)
			topicEntries += n
			vs = append(vs, v...)
		}
		if lines, ok := readGoLines(t, filepath.Join(mod, "internal", "core", "producer.go")); ok {
			v, n := checkCoreAreaLines(name+"/internal/core/producer.go", lines, areaProducer)
			producerEntries += n
			vs = append(vs, v...)
		}
		if lines, ok := readGoLines(t, filepath.Join(mod, "migrate.go")); ok {
			v, n := checkMigrateLines(name+"/migrate.go", lines)
			migrationCount += n
			vs = append(vs, v...)
		}
	}

	// 合成图防线：模板自带四模块俱在、各区有条目可判（fixture 失效防线）
	if modules < 4 {
		t.Fatalf("仅扫到 %d 个模块（应 ≥4：account/audit/example/system）", modules)
	}
	if moduleEntries < 6 {
		t.Fatalf("module.go 登记区仅判到 %d 条目（应 ≥6：面/任务/命令/消费者有货）", moduleEntries)
	}
	if topicEntries < 1 || producerEntries < 1 {
		t.Fatalf("core 词汇表/发送函数区未扫到条目（example 应各 ≥1）：topics=%d producer=%d",
			topicEntries, producerEntries)
	}
	if migrationCount < 3 {
		t.Fatalf("具名迁移区仅判到 %d 条目（audit 应 ≥3）", migrationCount)
	}
	for _, v := range vs {
		t.Error(v)
	}
}

// readGoLines 读 Go 源文件按行切（不存在返回 ok=false——文件缺席的模块合法）。
func readGoLines(t *testing.T, path string) ([]string, bool) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false
		}
		t.Fatalf("read %s failed: %v", path, err)
	}
	return strings.Split(string(b), "\n"), true
}

// TestRegistrationOrderSynthetic 合成树防空转：乱序/锚后条目/键提取失配/重复键
// 四型违例逐一验红（消息点名文件、区与首对乱序或两行号），有序与扇出形态验绿。
func TestRegistrationOrderSynthetic(t *testing.T) {
	// a) 任务区乱序（beta 排在 alpha 前）→ 红且点名首对
	disordered := []string{
		"package synth",
		"",
		"func (m *module) Register() {",
		"\tregistry.RegisterJob(registry.Job{",
		"\t\tName: \"synth.beta\",",
		"\t})",
		"",
		"\tregistry.RegisterJob(registry.Job{",
		"\t\tName: \"synth.alpha\",",
		"\t})",
		"",
		"\t// NOTE: 新面登记加在此处之前",
		"",
		"\t// NOTE: 新任务登记加在此处之前",
		"",
		"\t// NOTE: 新命令登记加在此处之前",
		"",
		"\t// NOTE: 新消费者登记加在此处之前",
		"",
		"}",
	}
	vs, n := checkModuleRegisterAreas("modules/synth/module.go", disordered)
	if n != 2 {
		t.Fatalf("乱序合成树应判到 2 条任务条目，got %d", n)
	}
	if len(vs) != 1 || !strings.Contains(vs[0], "任务登记区") ||
		!strings.Contains(vs[0], `"synth.beta"`) || !strings.Contains(vs[0], `"synth.alpha"`) {
		t.Fatalf("乱序违例应点名区名与首对键，got: %v", vs)
	}

	// b) 同树正序（alpha 条目整块换到前）→ 绿
	sortedTree := append([]string{}, disordered...)
	for k := 0; k < 3; k++ {
		sortedTree[3+k], sortedTree[7+k] = sortedTree[7+k], sortedTree[3+k]
	}
	if vs, _ := checkModuleRegisterAreas("modules/synth/module.go", sortedTree); len(vs) != 0 {
		t.Fatalf("正序合成树不应有违规，got: %v", vs)
	}

	// c) 任务条目落到锚下方 → 红点名锚后
	belowAnchor := []string{
		"package synth",
		"",
		"func (m *module) Register() {",
		"\t// NOTE: 新面登记加在此处之前",
		"",
		"\t// NOTE: 新任务登记加在此处之前",
		"",
		"\tregistry.RegisterJob(registry.Job{",
		"\t\tName: \"synth.late\",",
		"\t})",
		"",
		"\t// NOTE: 新命令登记加在此处之前",
		"",
		"\t// NOTE: 新消费者登记加在此处之前",
		"",
		"}",
	}
	vs, n = checkModuleRegisterAreas("modules/synth/module.go", belowAnchor)
	if n != 1 || len(vs) != 1 || !strings.Contains(vs[0], "锚后") || !strings.Contains(vs[0], `"synth.late"`) {
		t.Fatalf("锚后条目应红点名，got n=%d vs: %v", n, vs)
	}

	// d) 发送函数落到锚下方（producer 骨架几何倒置）→ 红点名锚后
	producerBelow := []string{
		"package core",
		"",
		"// NOTE: 新发送函数加在此处之前",
		"",
		"func PublishTest(ctx context.Context, data []byte) error {",
		"\treturn nil",
		"}",
		"",
	}
	vs, n = checkCoreAreaLines("modules/synth/internal/core/producer.go", producerBelow, areaProducer)
	if n != 1 || len(vs) != 1 || !strings.Contains(vs[0], "锚后") {
		t.Fatalf("producer 锚后条目应红点名，got n=%d vs: %v", n, vs)
	}

	// e) 面登记键=第二实参（挂载目标）；空键（尾逗号形态）= 提取失配
	if key, ok := routesKeyFn("registry.RegisterRoutes(registry.PortOpenAPI, openapi.Register)"); !ok || key != "openapi.Register" {
		t.Fatalf("面登记键应取第二实参，got %q ok=%v", key, ok)
	}
	if key, ok := routesKeyFn("registry.RegisterRoutes(registry.PortUser,)"); ok || key != "" {
		t.Fatalf("空键应按提取失配返回 ok=false，got %q ok=%v", key, ok)
	}

	// f) 具名迁移乱序（0002 先于 0001）→ 红；正序 → 绿
	migBase := func(a, b string) []string {
		return []string{
			"package synth",
			"",
			"func registerMigration() {",
			"\tfor _, m := range []registry.Migration{",
			"\t\t{",
			"\t\t\tName:      \"" + a + "\",",
			"\t\t\tUp:        nil,",
			"\t\t},",
			"\t\t{",
			"\t\t\tName:      \"" + b + "\",",
			"\t\t\tUp:        nil,",
			"\t\t},",
			"",
			"\t\t// NOTE: 新迁移在此登记（新表/索引一律追加新编号，不回填既有迁移）",
			"",
			"\t} {",
			"\t\t_ = m",
			"\t}",
			"}",
		}
	}
	vs, n = checkMigrateLines("modules/synth/migrate.go", migBase("0002_later", "0001_earlier"))
	if n != 2 || len(vs) != 1 || !strings.Contains(vs[0], "具名迁移区") || !strings.Contains(vs[0], `"0002_later"`) {
		t.Fatalf("迁移乱序应红点名，got n=%d vs: %v", n, vs)
	}
	if vs, _ = checkMigrateLines("modules/synth/migrate.go", migBase("0001_earlier", "0002_later")); len(vs) != 0 {
		t.Fatalf("迁移正序不应有违规，got: %v", vs)
	}

	// g) 键提取失配（任务条目缺 Name）→ 红点名形态漂移
	noName := []string{
		"package synth",
		"",
		"func (m *module) Register() {",
		"\tregistry.RegisterJob(registry.Job{",
		"\t\tSpec: \"*/10 * * * *\",",
		"\t})",
		"",
		"\t// NOTE: 新面登记加在此处之前",
		"",
		"\t// NOTE: 新任务登记加在此处之前",
		"",
		"\t// NOTE: 新命令登记加在此处之前",
		"",
		"\t// NOTE: 新消费者登记加在此处之前",
		"",
		"}",
	}
	vs, _ = checkModuleRegisterAreas("modules/synth/module.go", noName)
	if len(vs) != 1 || !strings.Contains(vs[0], "键提取失配") {
		t.Fatalf("键提取失配应红，got: %v", vs)
	}

	// h) 任务区重复（同名两条）→ 红点名两行
	dupJob := []string{
		"package synth", "",
		"func (m *module) Register() {",
		"\tregistry.RegisterJob(registry.Job{",
		"\t\tName: \"synth.dup\",",
		"\t})", "",
		"\tregistry.RegisterJob(registry.Job{",
		"\t\tName: \"synth.dup\",",
		"\t})", "",
		"\t// NOTE: 新任务登记加在此处之前", "",
	}
	vs, n = checkModuleRegisterAreas("modules/synth/module.go", dupJob)
	if n != 2 || len(vs) != 1 || !strings.Contains(vs[0], "任务登记区") ||
		!strings.Contains(vs[0], "重复登记") || !strings.Contains(vs[0], `"synth.dup"`) || !strings.Contains(vs[0], "行 4 与行 8") {
		t.Fatalf("重复任务应红点名两行，got n=%d vs: %v", n, vs)
	}
	// i) 消费者扇出：同 Topic 异 Handle → 绿；Handle 逆序 → 乱序红
	fanout := func(h1, h2 string) []string {
		return []string{
			"package synth", "",
			"func (m *module) Register() {",
			"\tregistry.RegisterConsumer(registry.Consumer{",
			"\t\tEngine: \"redis\",",
			"\t\tTopic:  core.TopicA,",
			"\t\tHandle: " + h1 + ",",
			"\t})", "",
			"\tregistry.RegisterConsumer(registry.Consumer{",
			"\t\tEngine: \"redis\",",
			"\t\tTopic:  core.TopicA,",
			"\t\tHandle: " + h2 + ",",
			"\t})", "",
			"\t// NOTE: 新消费者登记加在此处之前", "",
			"}",
		}
	}
	if vs, _ := checkModuleRegisterAreas("modules/synth/module.go", fanout("consumer.AHandler", "consumer.BHandler")); len(vs) != 0 {
		t.Fatalf("同 Topic 异 Handle 扇出应绿，got: %v", vs)
	}
	if vs, _ := checkModuleRegisterAreas("modules/synth/module.go", fanout("consumer.BHandler", "consumer.AHandler")); len(vs) != 1 || !strings.Contains(vs[0], "乱序") {
		t.Fatalf("同 Topic Handle 逆序应红乱序，got: %v", vs)
	}
	// j) 同 Topic 同 Handle → 重复红
	if vs, _ := checkModuleRegisterAreas("modules/synth/module.go", fanout("consumer.AHandler", "consumer.AHandler")); len(vs) != 1 ||
		!strings.Contains(vs[0], "消费者登记区") || !strings.Contains(vs[0], "重复登记") {
		t.Fatalf("同 Topic 同 Handle 应红重复，got: %v", vs)
	}
	// k) 词汇表 const 重名 → 红
	dupConst := []string{
		"package core", "",
		"const TopicDup = \"a\"", "",
		"const TopicDup = \"b\"", "",
		"// NOTE: 新 topic 常量加在此处之前",
	}
	if vs, _ := checkCoreAreaLines("modules/synth/internal/core/topics.go", dupConst, areaTopics); len(vs) != 1 || !strings.Contains(vs[0], "重复登记") {
		t.Fatalf("词汇表重名应红，got: %v", vs)
	}
	// l) 面区同挂载目标异端口 → 重复红
	dupRoutes := []string{
		"package synth", "",
		"func (m *module) Register() {",
		"\tregistry.RegisterRoutes(registry.PortUser, userapi.Register)", "",
		"\tregistry.RegisterRoutes(registry.PortAdmin, userapi.Register)", "",
		"\t// NOTE: 新面登记加在此处之前", "",
	}
	if vs, _ := checkModuleRegisterAreas("modules/synth/module.go", dupRoutes); len(vs) != 1 ||
		!strings.Contains(vs[0], "重复登记") || !strings.Contains(vs[0], `"userapi.Register"`) {
		t.Fatalf("同挂载目标异端口应红重复，got: %v", vs)
	}
	// m) 消费者键提取：单行形态、行尾注释、缺 Handle 失配
	if key, ok := consumerKeyFn("registry.RegisterConsumer(registry.Consumer{Engine: \"redis\", Topic: core.TopicX, Handle: consumer.XHandler})"); !ok || key != "core.TopicX\nconsumer.XHandler" {
		t.Fatalf("单行形态键应取 Topic+Handle，got %q ok=%v", key, ok)
	}
	for _, c := range []string{
		"registry.RegisterConsumer(registry.Consumer{\n\tTopic: core.TopicD,\n\tHandle: consumer.DHandler, // 备注\n})",
		"registry.RegisterConsumer(registry.Consumer{\n\tTopic: core.TopicD,\n\tHandle: consumer.DHandler // 备注\n})",
	} {
		if key, ok := consumerKeyFn(c); !ok || key != "core.TopicD\nconsumer.DHandler" {
			t.Fatalf("行尾注释形态键应取表达式本体，got %q ok=%v", key, ok)
		}
	}
	if _, ok := consumerKeyFn("registry.RegisterConsumer(registry.Consumer{\n\tTopic: core.TopicE,\n})"); ok {
		t.Fatal("缺 Handle 应按提取失配返回 ok=false")
	}
	// n) Handler 原生形态（注册表 Handle/Handler 二选一）：键照常提取；同 Topic 同 Handler 红、
	// 与 Handle 形态并存（表达式不同）绿
	if key, ok := consumerKeyFn("registry.RegisterConsumer(registry.Consumer{\n\tTopic: core.TopicN,\n\tHandler: consumer.NativeHandler,\n})"); !ok || key != "core.TopicN\nconsumer.NativeHandler" {
		t.Fatalf("Handler 原生形态键应取 Topic+Handler 表达式，got %q ok=%v", key, ok)
	}
	nativeDup := []string{
		"package synth", "",
		"func (m *module) Register() {",
		"\tregistry.RegisterConsumer(registry.Consumer{",
		"\t\tEngine: \"redis\",",
		"\t\tTopic:  core.TopicN,",
		"\t\tHandler: consumer.NativeHandler,",
		"\t})", "",
		"\tregistry.RegisterConsumer(registry.Consumer{",
		"\t\tEngine: \"redis\",",
		"\t\tTopic:  core.TopicN,",
		"\t\tHandler: consumer.NativeHandler,",
		"\t})", "",
		"\t// NOTE: 新消费者登记加在此处之前", "",
	}
	if vs, _ := checkModuleRegisterAreas("modules/synth/module.go", nativeDup); len(vs) != 1 || !strings.Contains(vs[0], "重复登记") {
		t.Fatalf("Handler 原生形态同 Topic 同 Handler 应红重复，got: %v", vs)
	}
	// 首条目换成 Handle 形态（表达式字典序在前）：两种形态并存、表达式不同 → 绿
	nativeMixed := append([]string{}, nativeDup...)
	nativeMixed[6] = "\t\tHandle: consumer.BridgedHandler,"
	if vs, _ := checkModuleRegisterAreas("modules/synth/module.go", nativeMixed); len(vs) != 0 {
		t.Fatalf("Handler 与 Handle 形态并存（表达式不同）应绿，got: %v", vs)
	}
}

// TestRegistrationOrderSyntheticTwoFacesSkeleton new-module 多面骨架发射序钉：
// mooth new-module --faces user,admin 按面名字典序发射（adminapi 在前；面发射
// 排序自 mooth v0.15.1 生效，用户参数序不再决定发射序），与登记区字典序守护
// 同向——生成的多面骨架对守护开局即绿。
func TestRegistrationOrderSyntheticTwoFacesSkeleton(t *testing.T) {
	twoFaces := []string{
		"package synth",
		"",
		"func (m *module) Register() {",
		"\t// 管理端：挂载 synth 模块路由",
		"\tregistry.RegisterRoutes(registry.PortAdmin, adminapi.Register)",
		"",
		"\t// 用户端：挂载 synth 模块路由",
		"\tregistry.RegisterRoutes(registry.PortUser, userapi.Register)",
		"",
		"\t// NOTE: 新面登记加在此处之前",
		"",
		"\t// NOTE: 新任务登记加在此处之前",
		"",
		"\t// NOTE: 新命令登记加在此处之前",
		"",
		"\t// NOTE: 新消费者登记加在此处之前",
		"",
		"}",
	}
	vs, n := checkModuleRegisterAreas("modules/synth/module.go", twoFaces)
	if n != 2 || len(vs) != 0 {
		t.Fatalf("多面发射序骨架应零违规，got n=%d vs: %v", n, vs)
	}
}
