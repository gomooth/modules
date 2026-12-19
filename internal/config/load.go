package config

import (
	"bytes"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
	"github.com/gomooth/xerror"
)

// LoadOptions 配置加载的入参：启动期环境标识解析结果、.env 文件路径与主变量源。
type LoadOptions struct {
	// StartupEnv 启动期环境标识的解析结果（旗标 > 环境变量 > 配置文件；.env 的
	// <前缀>_APP_ENV 由 Load 自行补入第三级）：档位 Profile 选择叠加的覆盖层，
	// 非空 Value 写入 [app].env（先于校验，校验看到的是最终环境）。零值表示
	// 旗标与进程环境都未给出——先看 .env 的 <前缀>_APP_ENV，仍落空则档位退回
	// 主文件 [app].env 推导，最终配置保留文件里的环境取值。
	StartupEnv EnvResolution

	// EnvFile .env 文件路径；空取首个主文件同目录的 .env。文件不存在按未提供
	// 处理，不报错。
	EnvFile string

	// DisableDotenv 禁用 .env：不读文件、不进 Files 与监听集合、其
	// <前缀>_APP_ENV 不参与环境标识——测试进程据此与开发者本机的 .env 隔离。
	DisableDotenv bool

	// Vars 主变量源：nil 取进程环境变量；非 nil 时优先于进程环境。无论是否
	// 指定，.env（EnvFile）始终作为回退层参与查值——主源未命中的变量落到
	// .env，进程环境与 .env 互为补充而非二选一。DisableDotenv 时无回退层。
	Vars VarSource
}

// Loaded 配置加载结果：最终配置、加载期的告警、实际读取的文件（按加载序）与
// 热重载的监听集合。
type Loaded struct {
	Config   *ProjectConfig
	Warnings []Warning
	Files    []string
	// Watch 热重载的监听集合：Files 之外无条件纳入 .env 与各主文件当前档位的
	// 覆盖层——启动时不存在、运行期才创建的文件同样要触发重载（不存在时不读、
	// 不进 Files）。禁用 .env 时不含 .env；档位为空时不含覆盖层。
	Watch []string
}

// Load 加载配置：逐个主文件解析为树、按环境档位叠加同名覆盖层、多主文件依序
// 合并，变量引用展开后编码回文本再经结构化解析产出最终配置。不替换当前生效
// 配置——生效时点归调用方决定。
//
// 覆盖层按档位推导：启动期给出了环境标识（含未识别取值——按生产形态处理）
// 时以它为准、不回落主文件；未给出时先取 .env 的 <前缀>_APP_ENV（仍属启动期
// 输入），再未给出则跟随首个给出非空 [app].env 的主文件（EnvClass 归一化
// 归类，未识别取值不选层）。对应文件不存在则跳过，不报错；存在但不可读则
// 报错。Files 顺序为每个主文件后紧跟其实际加载的覆盖层，末尾是实际读取到的
// .env（均为绝对路径）。
func Load(mainFiles []string, opts LoadOptions) (*Loaded, error) {
	if len(mainFiles) == 0 {
		return nil, xerror.New("未提供配置文件")
	}

	// 变量源先于读文件装配：主源（指定来源或进程环境）+ .env 回退。禁用 .env
	// 时不读文件、无回退层
	var (
		dotenv map[string]string
		envAbs string
	)
	if !opts.DisableDotenv {
		envFile := opts.EnvFile
		if envFile == "" {
			envFile = filepath.Join(filepath.Dir(mainFiles[0]), ".env")
		}
		var err error
		if dotenv, err = LoadDotenv(envFile); err != nil {
			return nil, xerror.Wrapf(err, "解析 .env 失败 %s", envFile)
		}
		if envAbs, err = filepath.Abs(envFile); err != nil {
			return nil, xerror.Wrapf(err, "解析 .env 路径失败 %s", envFile)
		}
	}
	primary := opts.Vars
	if primary == nil {
		primary = EnvVars()
	}
	opts.Vars = ChainedVars(primary, MapVars(dotenv))

	// .env 的 <前缀>_APP_ENV 是环境标识的第三级输入（旗标 > 进程环境 > .env >
	// 配置文件）：前两级落空时取用，命中值同样决定覆盖层档位并写入最终配置
	if opts.StartupEnv.Value == "" {
		if resolved := ResolveStartupEnv("", dotenv[EnvKey(EnvSuffixAppEnv)], ""); resolved.Value != "" {
			resolved.Source = "dotenv"
			opts.StartupEnv = resolved
		}
	}

	var (
		chain    []loadedLayer
		files    []string
		absMains []string
		warnings []Warning
		profile  = opts.StartupEnv.Profile()
		// 启动期给出了环境标识（含未识别取值）时以它为准，不回落主文件
		// [app].env 推导——未识别取值按生产形态处理，不得套上文件档位的
		// 覆盖层
		deriveFromFile = opts.StartupEnv.Value == ""
	)
	for _, mainFile := range mainFiles {
		absMain, err := filepath.Abs(mainFile)
		if err != nil {
			return nil, xerror.Wrapf(err, "解析配置文件路径失败 %s", mainFile)
		}
		absMains = append(absMains, absMain)
		content, err := os.ReadFile(absMain)
		if err != nil {
			return nil, xerror.Wrapf(err, "读取配置文件失败 %s", absMain)
		}
		tree, mainMD, err := decodeTree(content)
		if err != nil {
			return nil, xerror.Wrapf(err, "解析配置文件失败 %s", absMain)
		}
		files = append(files, absMain)

		// 档位跟随首个给出非空 [app].env 的主文件，一经确定不再改写
		if deriveFromFile && profile == "" {
			if app, ok := tree["app"].(map[string]interface{}); ok {
				if envVal, ok := app["env"].(string); ok && envVal != "" {
					profile = EnvResolution{Kind: EnvClass(envVal)}.Profile()
				}
			}
		}
		if profile == "" {
			chain = append(chain, loadedLayer{tree: tree, md: mainMD})
			continue
		}

		// 覆盖层缺失即跳过（IsNotExist）；其余读取错误（权限等）如实报错，
		// 不静默当成未提供
		overlayFile := OverlayPath(absMain, profile)
		ovContent, err := os.ReadFile(overlayFile)
		if err != nil {
			if os.IsNotExist(err) {
				chain = append(chain, loadedLayer{tree: tree, md: mainMD})
				continue
			}
			return nil, xerror.Wrapf(err, "读取配置覆盖层失败 %s", overlayFile)
		}
		ovTree, ovMD, err := decodeTree(ovContent)
		if err != nil {
			return nil, xerror.Wrapf(err, "解析配置覆盖层失败 %s", overlayFile)
		}
		merged, ws, err := MergeTree(tree, ovTree, ovMD)
		if err != nil {
			return nil, xerror.Wrapf(err, "合并配置覆盖层失败 %s", overlayFile)
		}
		warnings = append(warnings, ws...)
		files = append(files, overlayFile)
		chain = append(chain, loadedLayer{tree: merged, md: ovMD})
	}
	if dotenv != nil {
		files = append(files, envAbs)
	}

	// 监听集合：Files 之外无条件纳入 .env 与各主文件当前档位的覆盖层——追加
	// 即去重，保持加载序
	watch := make([]string, 0, len(files)+1+len(absMains))
	seen := make(map[string]struct{}, cap(watch))
	addToWatch := func(p string) {
		if _, dup := seen[p]; dup {
			return
		}
		seen[p] = struct{}{}
		watch = append(watch, p)
	}
	for _, p := range files {
		addToWatch(p)
	}
	if !opts.DisableDotenv {
		// .env 所在目录不存在（-env-file 指向缺失目录）按未提供处理：目录都不
		// 存在时监听无从挂载，加进集合只会让 watcher 启动失败
		if _, err := os.Stat(filepath.Dir(envAbs)); err == nil {
			addToWatch(envAbs)
		}
	}
	if profile != "" {
		for _, absMain := range absMains {
			addToWatch(OverlayPath(absMain, profile))
		}
	}

	cfg, cfgWarnings, err := assemble(chain, opts)
	if err != nil {
		return nil, err
	}
	return &Loaded{
		Config:   cfg,
		Warnings: append(warnings, cfgWarnings...),
		Files:    files,
		Watch:    watch,
	}, nil
}

// loadedLayer 加载链的元素：该层的合并树与其解码元数据。元数据供该层作为
// 覆盖侧参与链上合并时判别表数组形态（[[x]] 追加、静态数组整体覆盖）；合并
// 层取覆盖层解码的元数据——其表数组键位与合并树一致，主文件自身数组若未被
// 覆盖层触及，链上后文同路径表数组按后层元数据追加，不受影响。
type loadedLayer struct {
	tree map[string]interface{}
	md   toml.MetaData
}

// assemble 合并链并产出最终配置：链首为底座、其余逐个合并（各层携带解码
// 元数据，表数组跨层按 ArrayHash 追加；主文件间的合并不是分层覆盖语义，
// MergeTree 的「overlay 引入 base 没有的顶层段」告警不在此产生）；变量引用
// 展开后编码回文本，再经结构化解析取得校验元数据。展开必须在解析之前完成
// ——变量值只落到被引用的键上、不参与结构解析（值里的段头不构成注入面），
// 而未识别键告警与模块私有键收集都依赖解码器对最终文本的判定。登记了配置
// 结构体的模块段从同一棵展开后的树按段解码（取的是合并后的值），其未消费键
// 并入未识别键告警。
func assemble(chain []loadedLayer, opts LoadOptions) (*ProjectConfig, []Warning, error) {
	if len(chain) == 0 {
		return nil, nil, xerror.New("配置链为空")
	}

	var warnings []Warning
	tree := chain[0].tree
	for _, layer := range chain[1:] {
		// 该告警只描述分层覆盖（同环境差异文件）；主文件链是受支持的完整
		// 配置拆分，后文新增顶层段属正常形态。MergeTree 仅此一种告警，
		// 链上合并一律不累积
		merged, _, err := MergeTree(tree, layer.tree, layer.md)
		if err != nil {
			return nil, nil, err
		}
		tree = merged
	}

	vars := opts.Vars
	if vars == nil {
		vars = EnvVars()
	}
	if err := ExpandTree(tree, vars); err != nil {
		return nil, nil, err
	}

	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(tree); err != nil {
		return nil, nil, xerror.Wrap(err, "编码合并后的配置树失败")
	}
	text := buf.Bytes()

	var cfg ProjectConfig
	md, err := toml.Decode(string(text), &cfg)
	if err != nil {
		return nil, nil, err
	}

	extraKeys, err := decodeModuleConfigs(tree, &cfg)
	if err != nil {
		return nil, nil, err
	}
	collectModuleExtras(text, md, &cfg)
	warnings = append(warnings, unrecognizedKeyWarnings(md, extraKeys)...)
	warnings = append(warnings, unknownModuleWarnings(&cfg)...)
	warnings = append(warnings, undeclaredModuleConfigWarnings()...)

	// 启动期环境标识写入最终配置（旗标/环境变量命中时覆盖文件取值），先于
	// 校验——出厂密钥拦截等按最终环境判定
	if opts.StartupEnv.Value != "" {
		cfg.App.Env = opts.StartupEnv.Value
	}

	cfgWarnings, err := cfg.validate()
	if err != nil {
		return nil, nil, err
	}
	return &cfg, append(warnings, cfgWarnings...), nil
}
