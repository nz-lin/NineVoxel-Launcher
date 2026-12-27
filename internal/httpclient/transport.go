// Package httpclient 提供启动器统一的 HTTP/1.1 兼容传输配置。
//
// Windows 系统代理（尤其本地 HTTP/2 CONNECT 代理）下，Go 的 HTTP/2 客户端会
// 在握手/流复用阶段长时间无响应。所有元数据、下载、运行时与内容请求统一
// 显式使用 HTTP/1.1，不依赖用户设置 GODEBUG=http2client=0；必要时由各客户端
// 自身超时与重试逻辑处理失败。
package httpclient

import (
	"crypto/tls"
	"net/http"
)

// UseHTTP11 将传输层固定为 HTTP/1.1（禁用自动 HTTP/2 升级）。
func UseHTTP11(transport *http.Transport) *http.Transport {
	if transport == nil {
		transport = &http.Transport{}
	}
	transport.ForceAttemptHTTP2 = false
	// 克隆传输可能继承包含 h2 的 TLS 配置。只禁用 HTTP/2 handler 仍会让
	// TLS 协商出 h2，随后被 HTTP/1.1 解码器误读，因此显式只公布 h1。
	tlsConfig := transport.TLSClientConfig
	if tlsConfig == nil {
		tlsConfig = &tls.Config{}
	} else {
		tlsConfig = tlsConfig.Clone()
	}
	tlsConfig.NextProtos = []string{"http/1.1"}
	transport.TLSClientConfig = tlsConfig
	// TLSNextProto 非 nil 会关闭 net/http 的自动 HTTP/2 配置。
	transport.TLSNextProto = make(map[string]func(string, *tls.Conn) http.RoundTripper)
	return transport
}
