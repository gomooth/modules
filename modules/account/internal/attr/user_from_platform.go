package attr

import "strings"

type UserFromPlatform uint

const (
	UserFromPlatformUndefined UserFromPlatform = iota
	UserFromPlatformAccount                    // 账号
	UserFromPlatformEmail                      // Email
	UserFromPlatformMobile                     // 手机号
	UserFromPlatformWechat                     // 微信
	UserFromPlatformAlipay                     // 支付宝
	UserFromPlatformWeibo                      // 新浪微博
	UserFromPlatformDouyin                     // 抖音
	UserFromPlatformFacebook                   // Facebook
	UserFromPlatformApple                      // Apple
	UserFromPlatformGoogle                     // 谷歌
	UserFromPlatformTwitter                    // Twitter
	UserFromPlatformTiktok                     // Tiktok
	UserFromPlatformOIDC                       // OIDC 统一身份认证
)

func ParseUserFromPlatform(str string) UserFromPlatform {
	str = strings.TrimSpace(strings.ToLower(str))
	switch str {
	case "email":
		return UserFromPlatformEmail
	case "mobile":
		return UserFromPlatformMobile
	case "wechat", "wechat-mp":
		return UserFromPlatformWechat
	case "alipay", "alipay-mp":
		return UserFromPlatformAlipay
	case "oidc":
		return UserFromPlatformOIDC
	default:
		return UserFromPlatformUndefined
	}
}
