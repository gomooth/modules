package oidc

import "context"

// DiscoverCall Discover 的一次调用记录。
type DiscoverCall struct {
	Cfg ProviderConfig
}

// BuildAuthorizeURLCall BuildAuthorizeURL 的一次调用记录。
type BuildAuthorizeURLCall struct {
	Cfg           ProviderConfig
	RedirectURI   string
	State         string
	Nonce         string
	CodeChallenge string
}

// ExchangeAndVerifyCall ExchangeAndVerify 的一次调用记录。
type ExchangeAndVerifyCall struct {
	Cfg           ProviderConfig
	RedirectURI   string
	Code          string
	CodeVerifier  string
	ExpectedNonce string
}

// FakeClient Client 的测试替身：结果经值字段预设（nil error 视为成功），调用
// 逐次留痕供断言；零值可用（未预设时返回对应零值结果）。供服务层与 HTTP 测试
// 注入；非并发安全（测试单协程使用）。
type FakeClient struct {
	// DiscoverVal/DiscoverErr Discover 的预设结果
	DiscoverVal *DiscoveryInfo
	DiscoverErr error
	// AuthorizeURL/AuthorizeErr BuildAuthorizeURL 的预设结果
	AuthorizeURL string
	AuthorizeErr error
	// IdentityVal/IdentityErr ExchangeAndVerify 的预设结果
	IdentityVal *Identity
	IdentityErr error

	DiscoverCalls  []DiscoverCall
	AuthorizeCalls []BuildAuthorizeURLCall
	ExchangeCalls  []ExchangeAndVerifyCall
}

var _ Client = (*FakeClient)(nil)

// Discover 返回预设结果并记录调用。
func (f *FakeClient) Discover(_ context.Context, cfg ProviderConfig) (*DiscoveryInfo, error) {
	f.DiscoverCalls = append(f.DiscoverCalls, DiscoverCall{Cfg: cfg})
	return f.DiscoverVal, f.DiscoverErr
}

// BuildAuthorizeURL 返回预设结果并记录调用。
func (f *FakeClient) BuildAuthorizeURL(_ context.Context, cfg ProviderConfig, redirectURI, state, nonce, codeChallenge string) (string, error) {
	f.AuthorizeCalls = append(f.AuthorizeCalls, BuildAuthorizeURLCall{
		Cfg:           cfg,
		RedirectURI:   redirectURI,
		State:         state,
		Nonce:         nonce,
		CodeChallenge: codeChallenge,
	})
	return f.AuthorizeURL, f.AuthorizeErr
}

// ExchangeAndVerify 返回预设结果并记录调用。
func (f *FakeClient) ExchangeAndVerify(_ context.Context, cfg ProviderConfig, redirectURI, code, codeVerifier, expectedNonce string) (*Identity, error) {
	f.ExchangeCalls = append(f.ExchangeCalls, ExchangeAndVerifyCall{
		Cfg:           cfg,
		RedirectURI:   redirectURI,
		Code:          code,
		CodeVerifier:  codeVerifier,
		ExpectedNonce: expectedNonce,
	})
	return f.IdentityVal, f.IdentityErr
}
