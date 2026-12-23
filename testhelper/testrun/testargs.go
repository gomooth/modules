package main

import (
	"fmt"
	"os/exec"
	"path"
	"sort"
	"strings"
)

// testArgs 一次 go test 命令行的拆分结果：flags 旗标、pkgs 包列表、
// rest 分隔符 "--" 及其后全部参数（透传给测试二进制，不再注入）
type testArgs struct {
	flags []string
	pkgs  []string
	rest  []string
}

// takeValueFlags 带独立值参数的 go test / go build 旗标表（来自 go help testflag、
// go help build）。等号形式（-count=1）自成一个 token 不落此表；可选值旗标
// （-shuffle、-cover、-buildvcs、-race 等）按无独立值处理，防止把包误吃成旗标值
var takeValueFlags = map[string]bool{
	"-bench": true, "-benchtime": true, "-blockprofile": true, "-count": true,
	"-covermode": true, "-coverpkg": true, "-coverprofile": true, "-cpuprofile": true,
	"-cpu": true, "-exec": true, "-fuzz": true, "-fuzzminimizetime": true,
	"-fuzztime": true, "-gcflags": true, "-gocoverdir": true, "-ldflags": true,
	"-list": true, "-memprofile": true, "-mutexprofile": true, "-o": true,
	"-outputdir": true, "-p": true, "-parallel": true, "-run": true,
	"-tags": true, "-testlogfile": true, "-timeout": true, "-trace": true,
	"-asmflags": true, "-mod": true, "-vet": true,
}

// splitTestArgs 把 go test 参数拆成旗标、包列表与 "--" 后透传三段：遇 "--" 其后
// 全部（含 "--"）进 rest 并停止；"- " 开头的 token 是旗标——命中独立值表的连同
// 下一个 token 进 flags，否则单个进 flags；其余进 pkgs。任一包参数以 .go 结尾
// （文件列表形态）返回 false，调用方不注入。
func splitTestArgs(args []string) (testArgs, bool) {
	var out testArgs
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			out.rest = append(out.rest, args[i:]...)
			break
		}
		if strings.HasPrefix(arg, "-") {
			if takeValueFlags[arg] && i+1 < len(args) {
				out.flags = append(out.flags, arg, args[i+1])
				i++
				continue
			}
			out.flags = append(out.flags, arg)
			continue
		}
		out.pkgs = append(out.pkgs, arg)
	}
	for _, pkg := range out.pkgs {
		if strings.HasSuffix(pkg, ".go") {
			return testArgs{}, false
		}
	}
	return out, true
}

// isVersionElement 判定 import path 末段是否版本元素：v 打头、次字符 1-9、其余全数字
func isVersionElement(elem string) bool {
	if len(elem) < 2 || elem[0] != 'v' || elem[1] < '1' || elem[1] > '9' {
		return false
	}
	for i := 2; i < len(elem); i++ {
		if elem[i] < '0' || elem[i] > '9' {
			return false
		}
	}
	return true
}

// execNameOf 镜像 go 命令的产物命名（DefaultExecName）：取 import path 末段，
// 末段为版本元素（v2、v10）时取上一段。模块模式恒成立（调用前已找到 go.mod），
// 不处理 GOPATH 单目录形态。
func execNameOf(importPath string) string {
	elem := path.Base(importPath)
	if elem != importPath && isVersionElement(elem) {
		return path.Base(path.Dir(importPath))
	}
	return elem
}

// pkgInfo go list 展开的一行结果：导入路径与包名
type pkgInfo struct {
	importPath string
	name       string
}

// listPackages 执行 go list -e -f '{{.ImportPath}}\t{{.Name}}' -- <pkgs> 展开包模式，
// cwd 即当前目录；命令非零退出返回 error。带 -e 时匹配失败的目录模式不致非零退出，
// 而是以模式原文回显 ImportPath（真实包的导入路径不会是相对路径形态），据此判失败。
func listPackages(pkgs []string) ([]pkgInfo, error) {
	argv := append([]string{"list", "-e", "-f", "{{.ImportPath}}\t{{.Name}}", "--"}, pkgs...)
	out, err := exec.Command("go", argv...).Output()
	if err != nil {
		return nil, err
	}
	data := strings.TrimRight(string(out), "\n")
	if data == "" {
		return nil, nil
	}
	infos := make([]pkgInfo, 0, strings.Count(data, "\n")+1)
	for _, line := range strings.Split(data, "\n") {
		ip, name, _ := strings.Cut(line, "\t")
		if isRelativeImportPath(ip) {
			return nil, fmt.Errorf("go list: 匹配失败的模式 %s", ip)
		}
		infos = append(infos, pkgInfo{importPath: ip, name: name})
	}
	return infos, nil
}

// isRelativeImportPath 判定是否相对路径形态（./ …、../ …、.、..）：真实导入路径
// 不会是相对路径，go list -e 对匹配失败的目录模式以模式原文回显 ImportPath
func isRelativeImportPath(ip string) bool {
	return ip == "." || ip == ".." ||
		strings.HasPrefix(ip, "./") || strings.HasPrefix(ip, "../")
}

// route 一路 go test 调用：包清单、分到的并发槽位数（0 = 未获槽，排队语义）与路序号
// （多路执行启动时按所在位置填入，产物子目录按它分）
type route struct {
	pkgs  []string
	slots int
	index int
}

// planRoutes 把同名测试包拆进多路 go test，归属按「键内序」：包按产物键（execNameOf）分组，
// 组内按 importPath 升序，第 k 名进第 k 路（唯一键全部进第 0 路），路数 = 最大重名数；
// 同路键唯一，同名包才需要拆路。这样归属只取决于本组的成员与顺序——加一个唯一键的包不挪
// 任何既有包（产物子目录 r<k> 稳定，缓存不因别处的增删而失配），同名组只在本组成员变化时
// 才可能顺延；路间不再均衡（第 0 路独大）。
// 槽位：路按包数降序，前 min(R, p) 路各 1 槽，余槽逐个加给最大的路（包数不减，恒为第 0 路），
// 其余路 slots=0；p<1 视为 1；无包返回 nil。
func planRoutes(pkgs []pkgInfo, p int) []route {
	if len(pkgs) == 0 {
		return nil
	}
	if p < 1 {
		p = 1
	}
	groups := make(map[string][]pkgInfo)
	for _, pkg := range pkgs {
		key := execNameOf(pkg.importPath)
		groups[key] = append(groups[key], pkg)
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys) // 键的处理顺序确定，路内包序随之确定
	routes := make([]route, 0, len(groups))
	for _, key := range keys {
		members := groups[key]
		sort.Slice(members, func(i, j int) bool { return members[i].importPath < members[j].importPath })
		for k, member := range members {
			for k >= len(routes) {
				routes = append(routes, route{})
			}
			routes[k].pkgs = append(routes[k].pkgs, member.importPath)
		}
	}
	// 槽位：路按包数降序；前 min(R, p) 路各 1 槽，余槽逐个加给最大的路
	m := len(routes)
	if p < m {
		m = p
	}
	sort.SliceStable(routes, func(i, j int) bool { return len(routes[i].pkgs) > len(routes[j].pkgs) })
	for i := 0; i < m; i++ {
		routes[i].slots = 1
	}
	routes[0].slots += p - m
	return routes
}
