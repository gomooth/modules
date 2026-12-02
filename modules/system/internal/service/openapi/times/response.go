package times

// Entity 服务器当前时间（时区/格式化时间/毫秒时间戳）。
type Entity struct {
	Zone      string `json:"zone"`
	Time      string `json:"time"`
	Timestamp int64  `json:"timestamp"`
}
