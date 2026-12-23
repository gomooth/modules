package registry

// RESTFulIgnore RESTFul 内容协商豁免登记项：Port 为所属端口，Method+Path 是
// 精确放行键（Path 为含前缀的完整路由模板）。
type RESTFulIgnore struct {
	Port   Port
	Method string
	Path   string
}

// RegisterRESTFulIgnore 登记流式/下载/浏览器直连端点的 RESTFul 内容协商豁免
// （面壳挂载相位（adminapi/main.go，配置解析后）经 RegisterRESTFulIgnore 登记）。用途：守卫链的 RESTFul 段
// 对这类端点按 method + 路由模板精确放行——它们不经内容协商（SSE、文件流、
// 浏览器直接访问，Accept 非 JSON 媒体类型，平台模块无从得知业务模块的这类
// 路由）。登记方用与路由注册处同一表达式拼前缀（facepath.Prefix，兼容目录/
// 域名两种端口隔离）。method 或 path 为空不入列；同一三元组重复登记忽略。
// 消费方契约：读取侧须在请求期调用 RESTFulIgnores 取豁免表，不得在守卫
// 构造期快照——登记可能晚于守卫构造（宿主模块挂载序不定）。
func RegisterRESTFulIgnore(port Port, method, fullPath string) {
	if method == "" || fullPath == "" {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	ig := RESTFulIgnore{Port: port, Method: method, Path: fullPath}
	for _, got := range restfulIgnores {
		if got == ig {
			return
		}
	}
	restfulIgnores = append(restfulIgnores, ig)
}

// RESTFulIgnores 取某端口的 RESTFul 内容协商豁免表（登记序；返回副本，改动
// 不回写注册表）。未登记返回空。须在请求期调用读取，不得在守卫构造期快照——
// 登记可能晚于守卫构造（宿主模块挂载序不定）。
func RESTFulIgnores(port Port) []RESTFulIgnore {
	mu.Lock()
	defer mu.Unlock()
	var out []RESTFulIgnore
	for _, ig := range restfulIgnores {
		if ig.Port == port {
			out = append(out, ig)
		}
	}
	return out
}
