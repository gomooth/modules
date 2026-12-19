package config

import (
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/gomooth/xerror"
)

// varNamePattern 展开变量的名字语法：大写字母或下划线开头，其余为大写字母、
// 数字、下划线。小写名（如 ${lower}）不是变量引用，原样保留。
var varNamePattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// secretFilePrefix secrets 文件引用前缀：值为 file:<路径> 时取文件内容
// （Docker secrets 约定）。
const secretFilePrefix = "file:"

// VarSource 变量取值来源：ExpandTree 展开引用时经它查变量值。
type VarSource interface {
	// Lookup 返回变量值与是否存在。
	Lookup(name string) (value string, ok bool)
}

// envVarSource 进程环境变量来源。
type envVarSource struct{}

func (envVarSource) Lookup(name string) (string, bool) {
	return os.LookupEnv(name)
}

// EnvVars 以进程环境变量为来源（变量来源里优先级最高的一层）。
func EnvVars() VarSource { return envVarSource{} }

// mapVarSource 固定键值表来源。
type mapVarSource map[string]string

func (m mapVarSource) Lookup(name string) (string, bool) {
	v, ok := m[name]
	return v, ok
}

// MapVars 以固定键值表为来源（.env 文件解析结果、测试注入）。
func MapVars(m map[string]string) VarSource { return mapVarSource(m) }

// chainedVars 先查 primary，未命中再查 fallback 的组合来源。
type chainedVars struct {
	primary, fallback VarSource
}

func (c chainedVars) Lookup(name string) (string, bool) {
	if v, ok := c.primary.Lookup(name); ok {
		return v, true
	}
	return c.fallback.Lookup(name)
}

// ChainedVars 组合两个来源：primary 命中即用，未命中回退 fallback。
func ChainedVars(primary, fallback VarSource) VarSource {
	return chainedVars{primary: primary, fallback: fallback}
}

// ExpandTree 对配置树做值级变量引用展开：递归 map 与 slice，只替换 string
// 值（bool/int/float 不动），原位写回。一轮替换不做递归展开——变量值里再
// 出现 `${…}` 不二次解析。
//
// 语法：`${NAME}` 未设置展开为空串；`${NAME:-d}` 未设置或空取缺省 d；
// `${NAME:?msg}` 未设置或空报错（错误带配置键路径，路径点号连接、slice 元素
// 带下标）；`$${` 转义为字面 `${`；`${…}` 内容不匹配变量名语法的整段原样
// 保留。查到变量值后经 resolveFileRef 解析 file: 前缀的 secrets 文件引用。
func ExpandTree(tree map[string]interface{}, vars VarSource) error {
	if tree == nil {
		return nil
	}
	for k, v := range tree {
		rep, err := expandValue(v, k, vars)
		if err != nil {
			return err
		}
		tree[k] = rep
	}
	return nil
}

// expandValue 展开单个树节点：string 值做替换；map 与 slice 递归（原位写回）；
// 其余类型原样返回。path 为该节点的配置键路径（点号连接、slice 元素带下标）。
func expandValue(v interface{}, path string, vars VarSource) (interface{}, error) {
	switch val := v.(type) {
	case string:
		return expandString(val, path, vars)
	case map[string]interface{}:
		for k, elem := range val {
			child := k
			if path != "" {
				child = path + "." + k
			}
			rep, err := expandValue(elem, child, vars)
			if err != nil {
				return nil, err
			}
			val[k] = rep
		}
		return val, nil
	case []interface{}:
		for i, elem := range val {
			rep, err := expandValue(elem, path+"["+strconv.Itoa(i)+"]", vars)
			if err != nil {
				return nil, err
			}
			val[i] = rep
		}
		return val, nil
	case []map[string]interface{}:
		// toml 的数组表（[[x]]）解码形态：元素是引用类型，逐元素按下标递归
		// 即原位写回，路径与普通数组一致
		for i, elem := range val {
			if _, err := expandValue(elem, path+"["+strconv.Itoa(i)+"]", vars); err != nil {
				return nil, err
			}
		}
		return val, nil
	default:
		return v, nil
	}
}

// expandString 展开字符串值里的引用。单遍扫描：`$${` 原样输出 `${`；`${`
// 读到最近的 `}` 为一个引用，内部解析见 expandRef；不成对的 `$`（如
// `pa$$word` 的字面美元符）原样保留；`${` 无闭合 `}` 时剩余部分原样保留。
func expandString(s, path string, vars VarSource) (string, error) {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] != '$' {
			b.WriteByte(s[i])
			i++
			continue
		}
		if i+2 < len(s) && s[i+1] == '$' && s[i+2] == '{' {
			b.WriteString("${") // $${ 转义为字面 ${
			i += 3
			continue
		}
		if i+1 >= len(s) || s[i+1] != '{' {
			b.WriteByte('$')
			i++
			continue
		}
		end := strings.IndexByte(s[i+2:], '}')
		if end < 0 {
			b.WriteString(s[i:]) // 无闭合 }：无可解析的引用，原样保留
			break
		}
		raw := s[i : i+2+end+1]
		rep, err := expandRef(raw, path, vars)
		if err != nil {
			return "", err
		}
		b.WriteString(rep)
		i += len(raw)
	}
	return b.String(), nil
}

// expandRef 展开单个引用（raw 形如 `${…}`）：按第一个 `:` 切出变量名与操作
// 符——无冒号为普通引用；`:?msg` / 空操作符（`${NAME:}`）为必选，未设置或空
// 报错；`:-d` 为缺省值，未设置或空取 d。变量名不合法或操作符不认识的整段
// 原样保留。
func expandRef(raw, path string, vars VarSource) (string, error) {
	content := raw[2 : len(raw)-1]
	name, op, hasOp := strings.Cut(content, ":")
	required := false
	var def string
	switch {
	case !hasOp: // ${NAME}
	case op == "" || op[0] == '?': // ${NAME:} / ${NAME:?msg}：必选
		required = true
	case op[0] == '-': // ${NAME:-default}
		def = op[1:]
	default: // 未知操作符：整段原样保留
		return raw, nil
	}
	if !varNamePattern.MatchString(name) {
		return raw, nil
	}

	v, ok := vars.Lookup(name)
	if !ok || v == "" {
		switch {
		case required:
			return "", xerror.Errorf("配置键 %s 引用的变量 %s 未设置%s", path, name, requiredMsg(op))
		case hasOp:
			v = def
		default:
			v = "" // ${NAME} 未设置 → 空串
		}
	}
	out, err := resolveFileRef(v)
	if err != nil {
		return "", xerror.Wrapf(err, "配置键 %s 引用的变量 %s 取值失败", path, name)
	}
	return out, nil
}

// requiredMsg 必选变量的报错尾巴：`:?` 带消息时消息前置冒号，无消息为空。
func requiredMsg(op string) string {
	if len(op) > 1 {
		return ":" + op[1:]
	}
	return ""
}

// resolveFileRef 解析配置值中的 secrets 文件引用：形如 file:<路径> 的值读取
// 文件内容并去掉首尾空白，其余原样返回。文件缺失或内容为空均报错——引用了
// 却取不到值属部署错误，静默成空串会把密码 / 密钥变成空值。
func resolveFileRef(v string) (string, error) {
	if !strings.HasPrefix(v, secretFilePrefix) {
		return v, nil
	}
	path := strings.TrimPrefix(v, secretFilePrefix)
	bs, err := os.ReadFile(path)
	if err != nil {
		return "", xerror.Wrapf(err, "读取 secrets 文件失败 %s", path)
	}
	content := strings.TrimSpace(string(bs))
	if content == "" {
		return "", xerror.Errorf("secrets 文件为空 %s", path)
	}
	return content, nil
}
