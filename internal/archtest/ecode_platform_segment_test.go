// 号段归一守护：位数分区纪律的源码与注册表双防线。
//  1. 源码面——shared/ 与 modules/ 生产代码零 <10000 业务码构造
//     （四位数段已归还中立库，仅上游保留码可用；残留即段域漂移）。
//  2. 注册表面——进程内全家族 10 段注册集与族平台码白名单对拍
//     （模板 shared 100xx/101xx + 框架域 102xx-105xx；未来任何仓在
//     10 段新增码须显式扩白名单，静默扩张即红）。
package archtest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"testing"

	xc "github.com/gomooth/xerror/xcode"

	"github.com/gomooth/framework/cache"
	"github.com/gomooth/mq"
	gomoothjwt "github.com/gomooth/pkg/http/jwt"
	gomoothmw "github.com/gomooth/pkg/http/middleware"
	"github.com/gomooth/pkg/storage"

	"server-api/shared/ecode"
	"server-api/testhelper"
)

// xcodeCtorRe 错误码构造调用的字面量首参（NewWithMessage / NewWithHTTPStatus）。
var xcodeCtorRe = regexp.MustCompile(`\b(?:NewWithMessage|NewWithHTTPStatus)\(\s*(-?\d+)`)

// TestNoReservedRangeBusinessCodes shared/ 与 modules/ 生产代码中错误码
// 构造的字面量码必须 ≥10000——<10000 数值域属中立库保留段。
func TestNoReservedRangeBusinessCodes(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root failed: %v", err)
	}
	trees := []string{filepath.Join(root, "shared"), filepath.Join(root, "modules")}
	ctorRe := regexp.MustCompile(`\.go$`)
	var violations []string
	for _, tree := range trees {
		err := filepath.WalkDir(tree, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if !ctorRe.MatchString(path) || filepath.Ext(path) != ".go" {
				return nil
			}
			if len(path) > 8 && path[len(path)-8:] == "_test.go" {
				return nil // 测试文件不在守护面（可断言历史码值）
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range xcodeCtorRe.FindAllStringSubmatch(string(data), -1) {
				code, err := strconv.Atoi(m[1])
				if err != nil {
					continue
				}
				if code >= 0 && code < 10000 {
					rel, _ := filepath.Rel(root, path)
					violations = append(violations, fmt.Sprintf("%s: 构造码 %d 落入中立库保留段（<10000，仅上游可用）", rel, code))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s failed: %v", tree, err)
		}
	}
	for _, v := range violations {
		t.Error(v)
	}
}

// TestPlatformSegmentRegistryWhitelist 进程内 10 段注册集必须与族平台码
// 白名单一致（共享语义码 + 框架域码，共 25 码）。import 链触发各域 init
// 注册；未来新增族平台码须同步扩本白名单。
func TestPlatformSegmentRegistryWhitelist(t *testing.T) {
	// 触发各域包 init 注册（引用防 import 裁剪）。
	_ = ecode.ErrorBadRequest
	_ = cache.ErrCacheMiss
	_ = mq.ErrMQPublish
	_ = gomoothjwt.ErrJWTSecretNotSet
	_ = gomoothmw.ErrIdempotencyFingerprintMismatch
	_ = storage.ErrStoragePathInvalid

	want := map[int]bool{}
	for _, c := range []int{
		// shared 通用语义码（100xx / 101xx；10002 随实体转换显式化退役）
		10001, 10003, 10004, 10005, 10006, 10007, 10008, 10009, 10010,
		10100, 10101, 10102, 10103, 10104,
		// 框架域码（102xx JWT / 103xx MQ / 104xx Cache / 105xx Storage /
		// 106xx 幂等件）
		10201, 10202, 10203, 10204,
		10301, 10302,
		10401, 10402, 10403,
		10501,
		10601, 10602, 10603,
	} {
		want[c] = true
	}

	got := map[int]bool{}
	var extra []int
	for _, c := range xc.AllCodes() {
		code := c.Code()
		if code >= 10000 && code < 11000 {
			if got[code] {
				t.Errorf("10 段注册表出现重复码 %d（注册器应已 panic，怀疑绕过 Register）", code)
			}
			got[code] = true
			if !want[code] {
				extra = append(extra, code)
			}
		}
	}
	var missing []int
	for c := range want {
		if !got[c] {
			missing = append(missing, c)
		}
	}
	sort.Ints(extra)
	sort.Ints(missing)
	for _, c := range extra {
		t.Errorf("10 段出现白名单外注册码 %d——新增族平台码须同步扩本守护白名单", c)
	}
	for _, c := range missing {
		t.Errorf("白名单码 %d 未出现在进程注册集——注册链断裂或 import 被裁剪", c)
	}
}
