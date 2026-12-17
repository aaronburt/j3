package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"
	"time"
)

var ErrBlockedAddress = errors.New("destination address is not allowed")

func blockedAddr(a netip.Addr) bool {
	a = a.Unmap()
	return !a.IsValid() ||
		a.IsLoopback() ||
		a.IsPrivate() ||
		a.IsLinkLocalUnicast() ||
		a.IsLinkLocalMulticast() ||
		a.IsInterfaceLocalMulticast() ||
		a.IsMulticast() ||
		a.IsUnspecified()
}

func checkDial(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBlockedAddress, err)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBlockedAddress, err)
	}
	if blockedAddr(addr) {
		return fmt.Errorf("%w: %s", ErrBlockedAddress, addr)
	}
	return nil
}

func safeDialContext(ctx context.Context, network, address string, resolver *net.Resolver) (net.Conn, error) {
	d := net.Dialer{Timeout: 15 * time.Second, Control: checkDial, Resolver: resolver}
	return d.DialContext(ctx, network, address)
}

func SafeDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return safeDialContext(ctx, network, address, nil)
}
