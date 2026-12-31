package server

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"llm-gateway/internal/store"
)

const (
	playgroundImageTimeout      = 20 * time.Second
	playgroundImageMaxBytes     = 20 << 20
	playgroundImageMaxRedirects = 3
)

var errBlockedImageHost = errors.New("image host resolves to a private or reserved address")

// Only raster formats are proxied. SVG is intentionally rejected: serving
// untrusted SVG same-origin can execute scripts when opened in a new tab.
var playgroundImageTypes = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/webp": "webp",
	"image/gif":  "gif",
	"image/avif": "avif",
}

func isAllowedImageScheme(scheme string) bool {
	return scheme == "http" || scheme == "https"
}

func canonicalImageType(mediaType string) string {
	if mediaType == "image/jpg" {
		return "image/jpeg"
	}
	return mediaType
}

// isPublicImageIP rejects loopback, private, link-local, carrier-grade NAT,
// documentation, benchmarking and reserved ranges so the proxy cannot reach
// internal services.
func isPublicImageIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		if v4[0] == 0 ||
			(v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127) ||
			(v4[0] == 192 && v4[1] == 0 && v4[2] == 0) ||
			(v4[0] == 198 && (v4[1] == 18 || v4[1] == 19)) ||
			v4[0] >= 240 {
			return false
		}
		return true
	}
	// IPv6 documentation (2001:db8::/32) and deprecated site-local (fec0::/10).
	if len(ip) == net.IPv6len {
		if ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0x0d && ip[3] == 0xb8 {
			return false
		}
		if ip[0] == 0xfe && (ip[1]&0xc0) == 0xc0 {
			return false
		}
	}
	return true
}

func (s *Server) newPlaygroundImageClient() *http.Client {
	transport := &http.Transport{
		// Ignore environment proxies so every hop goes through the address
		// validation in DialContext.
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, errors.New("image host has no address")
			}
			for _, item := range ips {
				if !s.allowPrivateImageHosts && !isPublicImageIP(item.IP) {
					return nil, errBlockedImageHost
				}
			}
			dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       60 * time.Second,
		DisableCompression:    true,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= playgroundImageMaxRedirects {
				return errors.New("too many redirects")
			}
			if !isAllowedImageScheme(req.URL.Scheme) || req.URL.Host == "" {
				return errors.New("invalid redirect target")
			}
			return nil
		},
	}
}

// handlePlaygroundImage proxies an upstream image URL for the admin console.
// It requires an active admin session, never forwards cookies, only allows
// public http/https hosts, limits the response size and restricts the served
// content type to raster images.
func (s *Server) handlePlaygroundImage(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	if raw == "" {
		writeError(w, http.StatusBadRequest, "invalid_url", "缺少图片地址")
		return
	}
	target, err := url.Parse(raw)
	if err != nil || target.Host == "" || !isAllowedImageScheme(target.Scheme) {
		writeError(w, http.StatusBadRequest, "invalid_url", "仅支持 http/https 图片地址")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), playgroundImageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_url", "无效的图片地址")
		return
	}
	req.Header.Set("Accept", "image/png, image/jpeg, image/webp, image/gif, image/avif;q=0.9, */*;q=0.1")
	req.Header.Set("User-Agent", "llm-gateway-image-proxy")

	client := s.playgroundImage
	if client == nil {
		client = s.newPlaygroundImageClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errBlockedImageHost) {
			writeError(w, http.StatusBadRequest, "image_host_blocked", "图片地址指向内网或保留地址")
			return
		}
		writeError(w, http.StatusBadGateway, "upstream_image_unavailable", "无法获取图片")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		writeError(w, http.StatusBadGateway, "upstream_image_error", "图片源返回异常状态")
		return
	}
	mediaType, _, parseErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if parseErr != nil {
		writeError(w, http.StatusBadGateway, "unsupported_image_type", "仅支持 PNG、JPEG、WebP、GIF、AVIF 图片")
		return
	}
	mediaType = canonicalImageType(strings.ToLower(mediaType))
	ext, ok := playgroundImageTypes[mediaType]
	if !ok {
		writeError(w, http.StatusBadGateway, "unsupported_image_type", "仅支持 PNG、JPEG、WebP、GIF、AVIF 图片")
		return
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, playgroundImageMaxBytes+1))
	if readErr != nil {
		writeError(w, http.StatusBadGateway, "upstream_image_unavailable", "读取图片失败")
		return
	}
	if len(data) == 0 {
		writeError(w, http.StatusBadGateway, "empty_image", "图片源返回空内容")
		return
	}
	if int64(len(data)) > playgroundImageMaxBytes {
		writeError(w, http.StatusBadGateway, "image_too_large", "图片超过 20 MiB 限制")
		return
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Disposition", `inline; filename="image.`+ext+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
