package gateway

import (
	"net"
	"sync"
	"time"
)

// proxyTrust decides whether the peer of a request is one of our own proxies,
// so that X-Forwarded-For is only believed when our proxy wrote it (táctica
// "resistir ataques: limitar la exposición"). Entries are IPs, CIDRs or host
// names; host names are resolved again at most every resolveEvery, so a proxy
// container that restarts with a new address keeps working.
type proxyTrust struct {
	any   bool
	nets  []*net.IPNet
	hosts []string

	mu         sync.Mutex
	resolved   []net.IP
	resolvedAt time.Time
	lookup     func(host string) ([]net.IP, error)
	now        func() time.Time
}

const (
	resolveEvery = 30 * time.Second
	// A peer that is not in the cache may be a proxy that just restarted with
	// a new address: resolve again, but at most once per retryMiss.
	retryMiss = time.Second
)

func newProxyTrust(entries []string) *proxyTrust {
	p := &proxyTrust{any: len(entries) == 0, lookup: net.LookupIP, now: time.Now}
	for _, e := range entries {
		if _, n, err := net.ParseCIDR(e); err == nil {
			p.nets = append(p.nets, n)
		} else if ip := net.ParseIP(e); ip != nil {
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			p.nets = append(p.nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
		} else {
			p.hosts = append(p.hosts, e)
		}
	}
	return p
}

func (p *proxyTrust) trusted(remoteAddr string) bool {
	if p.any {
		return true
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, n := range p.nets {
		if n.Contains(ip) {
			return true
		}
	}
	if len(p.hosts) == 0 {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	age := p.now().Sub(p.resolvedAt)
	if p.resolvedAt.IsZero() || age > resolveEvery {
		p.resolve()
	} else if !p.contains(ip) && age > retryMiss {
		p.resolve()
	}
	return p.contains(ip)
}

// resolve refreshes the cache. A failed lookup keeps the previous addresses:
// a DNS hiccup must not make the real proxy untrusted, which would put every
// user behind one rate-limit bucket.
func (p *proxyTrust) resolve() {
	var ips []net.IP
	failed := false
	for _, h := range p.hosts {
		found, err := p.lookup(h)
		if err != nil {
			failed = true
			continue
		}
		ips = append(ips, found...)
	}
	if failed && len(ips) == 0 {
		p.resolvedAt = p.now() // keep the old addresses, retry later
		return
	}
	p.resolved, p.resolvedAt = ips, p.now()
}

func (p *proxyTrust) contains(ip net.IP) bool {
	for _, r := range p.resolved {
		if r.Equal(ip) {
			return true
		}
	}
	return false
}
