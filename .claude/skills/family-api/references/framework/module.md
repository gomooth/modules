# framework/module

模块化单体的模块生命周期协议与 facade 契约基座：`IModule`（`Register` 接线相位——纯登记、零 IO、不可取消、不会失败；`Release` 释放相位——真 IO，经消费方释放链带超时收口）；`Facade`/`IFacade` 是跨模块契约的家族身份基座。

## 何时用 / 何时不用

每个 `modules/<域>` 的模块根实现 `IModule` 并进入装配清单（进清单 = 两个相位都有、都跑）；跨模块只读契约由模块 facade 嵌入 `Facade` 基座获得身份。与 `framework/app` 的边界：module 是装配期协议（登记/释放），app 是运行期编排（启停）；运行期组件实现 app.IApp，装配协议实现 module.IModule。

## 陷阱

- `Register` 内不得做 IO、不得失败：接线期只做纯登记（路由、消费者、迁移登记等），真初始化放 `Start`（app.IApp）或首次使用。
- `IFacade` 的契约身份只能经嵌入 `Facade` 基座获得，防误实现/误自称；模块间只准 import 对方 facade 根包（架构守护测试强制）。

## 最小示例

```go
type exampleModule struct {
    module.Facade // 家族身份基座
}

func (m *exampleModule) Register() { /* 纯登记：路由、消费者、迁移 */ }

func (m *exampleModule) Release(ctx context.Context) error { /* 真 IO 释放 */ return nil }

var _ module.IModule = (*exampleModule)(nil)
```

## 签名
`go doc -all github.com/gomooth/framework/module`
