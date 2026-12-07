package protocol

import (
	"fmt"
	"net"
)

// ParsePrivateCIDR accepts a prefix only when its entire range is contained in
// RFC1918 space or a loopback block. Checking only the first IP would accept
// ranges such as 10.0.0.0/7, which also contains public 11.0.0.0/8.
func ParsePrivateCIDR(value string) (*net.IPNet, error) {
	_, network, err := net.ParseCIDR(value)
	if err != nil {
		return nil, err
	}
	size, bits := network.Mask.Size()
	for _, allowed := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "::1/128"} {
		_, block, _ := net.ParseCIDR(allowed)
		blockSize, blockBits := block.Mask.Size()
		if bits == blockBits && size >= blockSize && block.Contains(network.IP) {
			return network, nil
		}
	}
	return nil, fmt.Errorf("CIDR must be entirely inside RFC1918 or loopback address space")
}
