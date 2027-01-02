# framework/validator
> 使用方零引用，用前评估收益。

基于 go-playground/validator 的结构体验证器：`NewStructValidator(data)` 构造，`Validate()` 执行校验；`Engine()` 暴露底层引擎供自定义配置。实现 `IValidator` 约定（`Validate() error`）。

## 何时用 / 何时不用

需要程序化校验结构体（非 HTTP 绑定路径，如消费者载荷、配置结构）时用；Gin 请求绑定自带 validator 时不必再包一层。标签语法与 go-playground/validator 一致。

## 陷阱

暂无记录。

## 最小示例

```go
sv := validator.NewStructValidator(payload)
if err := sv.Validate(); err != nil {
    return err // 校验失败，错误信息含字段与规则
}
_ = sv.Engine() // 底层 *validator.Validate，可注册自定义翻译/结构
```

## 签名
`go doc -all github.com/gomooth/framework/validator`
