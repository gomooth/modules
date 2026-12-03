package bootstrap

import (
	"fmt"
)

type Param struct {
	ConfigFilename  string
	RegisterServers []ServerType

	CMDParam *CMDBootParam
}

func (m Param) LogCategory() string {
	if len(m.RegisterServers) > 1 {
		return "all"
	}
	if m.CMDParam != nil {
		return "command"
	}

	if len(m.RegisterServers) == 0 {
		// 无运行形态（纯命令入口等）：类别缺省归 command（日志子目录隔离）
		return "command"
	}

	switch m.RegisterServers[0] {
	case InitServerTypeUser:
		return "user"
	case InitServerTypeAdmin:
		return "admin"
	case InitServerTypeOpenAPI:
		return "openapi"
	case InitServerTypeCronjob:
		return "cronjob"
	case InitServerTypeConsumer:
		return "consumer"
	default:
		return "default"
	}
}

type ServerType int

const (
	InitServerTypeUser ServerType = iota
	InitServerTypeAdmin
	InitServerTypeOpenAPI
	InitServerTypeCronjob
	InitServerTypeConsumer
)

type CMDBootParam struct {
	Name    string
	Timeout int
	Args    []string
}

type FlagSlice []string

func (f *FlagSlice) String() string {
	return fmt.Sprintf("%v", []string(*f))
}

func (f *FlagSlice) Set(value string) error {
	*f = append(*f, value)
	return nil
}
