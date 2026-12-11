// Package dnscheck is the "dns" monitor type: does a domain resolve, and
// optionally to the value we expect. It asks the system's resolver or a
// chosen DNS server for one record type (A, AAAA, CNAME, MX, TXT, NS or
// SRV) with the standard library's net.Resolver, and says in one short line
// what it found or why it failed, such as "no MX record found for
// example.com".
package dnscheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Type is the monitor type name the checker is registered under.
const Type = "dns"

// Checker checks DNS records. It is safe for concurrent use.
type Checker struct{}

// New returns the checker.
func New() *Checker {
	return &Checker{}
}

// Validate checks a config; see Config for the settings.
func (*Checker) Validate(raw json.RawMessage) error {
	_, err := parse(raw)
	return err
}

// Check looks the record up once. ctx's deadline is the monitor's timeout
// and bounds the whole lookup, retries of the resolver included.
func (*Checker) Check(ctx context.Context, raw json.RawMessage) check.Result {
	cfg, err := parse(raw)
	if err != nil {
		return down(err.Error())
	}
	start := time.Now()
	var limit time.Duration
	if deadline, ok := ctx.Deadline(); ok {
		limit = deadline.Sub(start)
	}

	records, err := lookup(ctx, resolverFor(cfg), cfg)
	latency := time.Since(start)
	result := func(status check.Status, msg string) check.Result {
		return check.Result{Status: status, Latency: latency, Message: msg}
	}
	notFound := fmt.Sprintf("no %s record found for %s", cfg.RecordType, trimDot(cfg.name))
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return result(check.Down, notFound)
		}
		return result(check.Down, describe(ctx, err, limit, cfg))
	}
	if len(records) == 0 {
		return result(check.Down, notFound)
	}

	shown := make([]string, len(records))
	found := cfg.expected == ""
	for i, r := range records {
		shown[i] = r.shown
		found = found || r.key == cfg.expected
	}
	if !found {
		return result(check.Down, fmt.Sprintf("expected %s, got %s", cfg.Expected, strings.Join(shown, ", ")))
	}
	return result(check.Up, "resolves to "+strings.Join(shown, ", "))
}

func down(msg string) check.Result { return check.Result{Status: check.Down, Message: msg} }

// resolverFor returns the system's resolver, or one that sends every query
// to the configured server. Go's own resolver is the only one that takes a
// Dial, so it is preferred there; it still reads resolv.conf for its retry
// settings, but the name is rooted, so no search domain is tried.
func resolverFor(cfg Config) *net.Resolver {
	if cfg.Resolver == "" {
		return net.DefaultResolver
	}
	server := cfg.resolver.String()
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, server)
		},
	}
}

// lookup asks r for cfg's record type.
func lookup(ctx context.Context, r *net.Resolver, cfg Config) ([]record, error) {
	var records []record
	switch cfg.RecordType {
	case TypeA, TypeAAAA:
		network := "ip4"
		if cfg.RecordType == TypeAAAA {
			network = "ip6"
		}
		addrs, err := r.LookupNetIP(ctx, network, cfg.name)
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			records = append(records, addrRecord(a))
		}
	case TypeCNAME:
		cname, err := r.LookupCNAME(ctx, cfg.name)
		if err != nil {
			return nil, err
		}
		// Without a CNAME record, LookupCNAME answers the name itself
		// when it has addresses.
		if nameKey(cname) != nameKey(cfg.name) {
			records = append(records, nameRecord(cname))
		}
	case TypeMX:
		mxs, err := r.LookupMX(ctx, cfg.name)
		if err != nil {
			return nil, err
		}
		for _, mx := range mxs {
			rec := nameRecord(mx.Host)
			rec.shown = strconv.Itoa(int(mx.Pref)) + " " + rec.shown
			records = append(records, rec)
		}
	case TypeTXT:
		txts, err := r.LookupTXT(ctx, cfg.name)
		if err != nil {
			return nil, err
		}
		for _, t := range txts {
			records = append(records, txtRecord(t))
		}
	case TypeNS:
		nss, err := r.LookupNS(ctx, cfg.name)
		if err != nil {
			return nil, err
		}
		for _, ns := range nss {
			records = append(records, nameRecord(ns.Host))
		}
	case TypeSRV:
		_, srvs, err := r.LookupSRV(ctx, "", "", cfg.name)
		if err != nil {
			return nil, err
		}
		for _, srv := range srvs {
			rec := nameRecord(srv.Target)
			rec.shown = fmt.Sprintf("%d %d %d %s", srv.Priority, srv.Weight, srv.Port, rec.shown)
			records = append(records, rec)
		}
	}
	return records, nil
}

// describe turns a lookup error other than "not found" into one short line.
func describe(ctx context.Context, err error, limit time.Duration, cfg Config) string {
	var dnsErr *net.DNSError
	isDNS := errors.As(err, &dnsErr)
	server := ""
	if isDNS {
		server = dnsErr.Server
	}
	if cfg.Resolver != "" {
		// The error names the server from resolv.conf that Dial was
		// asked for, not the one it dialed.
		server = cfg.resolver.String()
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded),
		isDNS && dnsErr.IsTimeout:
		if limit <= 0 {
			return "timed out"
		}
		return "timed out after " + roundLimit(limit).String()
	case errors.Is(err, context.Canceled):
		return "canceled"
	case isDNS && strings.HasSuffix(dnsErr.Err, "connection refused"):
		// net.DNSError keeps only the text of a network error, so the
		// text is all there is to go on. Over UDP this is an ICMP "port
		// unreachable": nothing listens there.
		return "no DNS server answers at " + server
	case isDNS:
		// Such as "server misbehaving" for SERVFAIL.
		return "DNS: " + dnsErr.Err
	}
	return err.Error()
}

// roundLimit rounds a timeout measured at the start of a check back to
// the configured value: whole seconds, or milliseconds below a second.
func roundLimit(d time.Duration) time.Duration {
	if d >= time.Second {
		return d.Round(time.Second)
	}
	return d.Round(time.Millisecond)
}
