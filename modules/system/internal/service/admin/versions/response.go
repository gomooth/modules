package versions

// Entity 当前构建版本信息（版本/构建时间/提交哈希/运行环境）。
type Entity struct {
	Version   string `json:"version"`
	BuildTime string `json:"buildTime"`
	GitCommit string `json:"gitCommit"`
	Env       string `json:"env"`
}
