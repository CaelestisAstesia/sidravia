package environment

import (
	"cmp"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"syscall"
	"time"
)

func newSystemObserver(logger *slog.Logger) Observer {
	return &systemObserver{
		collect: collectDarwinInterfaces, now: time.Now,
		interval: networkPollFallback, logger: logger,
	}
}

// Collect the actual IPv4 addresses for explicit binding. Interface medium
// and physical status remain unknown without evidence from a native observer.
func collectDarwinInterfaces() ([]NetworkInterface, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	facts := make([]NetworkInterface, 0, len(interfaces))
	for _, iface := range interfaces {
		addresses, err := iface.Addrs()
		if errors.Is(err, syscall.ENXIO) {
			continue // The interface disappeared between enumeration and read.
		}
		if err != nil {
			return nil, err
		}
		assignments := make([]IPv4AddressAssignment, 0, len(addresses))
		for _, address := range addresses {
			network, ok := address.(*net.IPNet)
			if !ok {
				continue
			}
			prefix, bits := network.Mask.Size()
			ip, valid := netip.AddrFromSlice(network.IP.To4())
			if valid && bits == 32 {
				assignments = append(assignments, IPv4AddressAssignment{Address: ip, PrefixLength: uint8(prefix)})
			}
		}
		slices.SortFunc(assignments, func(left, right IPv4AddressAssignment) int {
			if order := left.Address.Compare(right.Address); order != 0 {
				return order
			}
			return cmp.Compare(left.PrefixLength, right.PrefixLength)
		})
		state := OperationalStateDown
		if iface.Flags&net.FlagUp != 0 {
			state = OperationalStateUp
		}
		entry, err := NewNetworkInterface(NetworkInterfaceFacts{
			InterfaceID: InterfaceID(iface.Name), DisplayName: iface.Name,
			OperationalState: state, PhysicalMedium: PhysicalMediumUnknown,
			AddressAssignmentMethod: AddressAssignmentUnknown,
			HardwareAddress:         iface.HardwareAddr, IPv4AddressAssignments: slices.Compact(assignments),
		})
		if err != nil {
			return nil, err
		}
		facts = append(facts, entry)
	}
	slices.SortFunc(facts, func(left, right NetworkInterface) int { return cmp.Compare(left.InterfaceID, right.InterfaceID) })
	return facts, nil
}
