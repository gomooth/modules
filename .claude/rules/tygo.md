---
paths:
  - "/modules/*/internal/service/**"
  - "/modules/*/internal/ecode/**"
---

# tygo 标签约定

契约结构体会生成 TS 类型（tygo），四条约定保证生成类型可用：

- 请求结构体里「可以不传」的字段带 `omitempty`——生成的 TS 类型据此把该字段标为可选；
- GET 参数在 `form` 标签旁写同名 `json` 标签（tygo 读 json 标签，缺了生成的类型字段名为空）；
- 契约结构体嵌入另一个契约结构体时带 `tstype:"-,extends"`——生成 TS 用 extends 继承，
  而不是把嵌入字段摊平。
- 能力包引用的本模块 `attr` 类型（`attr.Xxx`）tygo 不解析跨包、会回退成 `any`——在该包 `tygo.yaml` 条目用 `type_mappings` 映射成同名类型，并经 frontmatter 从同批生成的 `*-attr.ts` 引入

`make gen:types` 生成到 `storage/.gen/`（不入库）；按包在 `tygo.yaml` 追加 `packages` 条目。
