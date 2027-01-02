# pkg/storage

文件存储抽象：公开存储 `Public`（`{root}/public` 下，可生成访问 URL）与私有存储 `Disk`/`Temp`；链式定位文件（`AppendDir` + `SetName`），`IStorage` 提供 `Dir`/`Path`/`Filename`，公开侧另有 `URL`/`URLWithHost`。路径安全校验失败返回 `ErrStoragePathInvalid`（错误码 105xx）。

## 何时用 / 何时不用

上传落盘、临时文件、静态资源路径拼装用本包，不手工拼路径字符串（路径穿越校验已内置）。从文件名或既有 URL 反解定位用 `PublicFromFile`/`PublicFromUrl`。对象存储（S3/OSS）不在本包范围——本包只管本地磁盘形态。

## 陷阱

- `Disk(dir)` 的 dir 为 `"tmp"`/`"temp"` 时自动落到系统临时目录；`Temp` 固定落在系统临时目录的 `go-pkg` 子目录下。
- `URL()` 返回不含 host 的访问链接，带域名用 `URLWithHost(host)`。
- 存储根目录经 `WithRoot` 配置；`PublicFromFile`/`PublicFromUrl` 从文件名或既有 URL 反解目录与文件名。

## 最小示例

```go
pub := storage.Public(storage.WithRoot(root)).AppendDir("avatar").SetName("a.png")
path, err := pub.Path()
url, err := pub.URLWithHost("https://cdn.example.com")

tmp := storage.Temp() // 私有临时文件
_ = tmp
```

## 签名
`go doc -all github.com/gomooth/pkg/storage`
