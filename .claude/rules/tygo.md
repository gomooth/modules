---
paths:
  - "/modules/*/internal/service/**"
  - "/modules/*/internal/ecode/**"
---

# tygo 标签约定

契约结构体会生成 TS 类型（tygo），三条约定保证生成类型可用：

- 请求结构体里「可以不传」的字段带 `omitempty`——生成的 TS 类型据此把该字段标为可选；
- GET 参数在 `form` 标签旁写同名 `json` 标签（tygo 读 json 标签，缺了生成的类型字段名为空）；
- 契约结构体嵌入另一个契约结构体时带 `tstype:"-,extends"`——生成 TS 用 extends 继承，
  而不是把嵌入字段摊平。

`make gen:types` 生成到 `storage/.gen/`（不入库）；按包在 `tygo.yaml` 追加 `packages` 条目。
