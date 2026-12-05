//go:build windows

package report

import (
	"context"
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	openuem_nats "github.com/open-uem/nats"
)

type networkAdapterInfo struct {
	Index               uint32
	InterfaceIndex      uint32
	MACAddress          string
	Name                string
	NetConnectionStatus uint16
	Speed               uint64
}

type networkAdapterWithInterfaceIndex struct {
	openuem_nats.NetworkAdapter
	interfaceIndex  uint32
	interfaceMetric uint32
}

type ip4RouteTable struct {
	InterfaceIndex int32
	Metric1        int32
}

type networkAdapterConfiguration struct {
	DefaultIPGateway     []string
	DHCPEnabled          bool
	IPConnectionMetric   uint32
	DNSDomain            string
	DHCPLeaseExpires     time.Time
	DHCPLeaseObtained    time.Time
	DNSServerSearchOrder []string
	IPAddress            []string
	IPSubnet             []string
}

func (r *Report) getNetworkAdaptersInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: network adapters info has been requested")
	}

	err := r.getNetworkAdaptersFromWMI()
	if err != nil {
		log.Printf("[ERROR]: could not get network adapters information from WMI Win32_NetworkAdapter: %v", err)
		return err
	} else {
		log.Printf("[INFO]: network adapters information has been retrieved from WMI Win32_NetworkAdapter")
	}
	return nil
}

func (r *Report) getNetworkAdaptersFromWMI() error {
	// Get active network adapters info
	// Ref: https://devblogs.microsoft.com/scripting/using-powershell-to-find-connected-network-adapters/
	// Ref: https://stackoverflow.com/questions/7822708/netaddresses-always-null-in-win32-networkadapter-query
	var networkInfoDst []networkAdapterInfo

	namespace := `root\cimv2`
	qNetwork := "SELECT Index, InterfaceIndex, MACAddress, Name, NetConnectionStatus, Speed FROM Win32_NetworkAdapter"

	ctx := context.Background()
	err := WMIQueryWithContext(ctx, qNetwork, &networkInfoDst, namespace)
	if err != nil {
		return err
	}
	adapters := []networkAdapterWithInterfaceIndex{}
	for _, v := range networkInfoDst {
		myNetworkAdapter := openuem_nats.NetworkAdapter{}

		if v.NetConnectionStatus == 2 {
			var networkAdapterDst []networkAdapterConfiguration

			speed := v.Speed / 1_000_000
			speedInUnits := "Mbps"
			isGbps := v.Speed/1000_000_000 > 0
			if isGbps {
				speedInUnits = "Gbps"
				speed = speed / 1000
			}
			myNetworkAdapter.Speed = fmt.Sprintf("%d %s", speed, speedInUnits)
			myNetworkAdapter.Name = v.Name
			myNetworkAdapter.MACAddress = v.MACAddress

			// This query would not be acceptable in general as it could lead to sql injection, but we're using a where condition using a
			// index value retrieved by WMI it's not user generated input
			namespace = `root\cimv2`
			qNetwork := fmt.Sprintf("SELECT DefaultIPGateway, DHCPEnabled, IPConnectionMetric, DHCPLeaseExpires, DHCPLeaseObtained, DNSDomain, DNSServerSearchOrder, IPAddress, IPSubnet FROM Win32_NetworkAdapterConfiguration WHERE Index = %d", v.Index)

			err = WMIQueryWithContext(ctx, qNetwork, &networkAdapterDst, namespace)
			if err != nil {
				return err
			}

			if len(networkAdapterDst) != 1 {
				return fmt.Errorf("got wrong network adapter configuration result set")
			}
			config := &networkAdapterDst[0]

			myNetworkAdapter.Addresses, myNetworkAdapter.Subnet = selectPreferredIPConfig(config.IPAddress, config.IPSubnet)

			myNetworkAdapter.DefaultGateway = strings.Join(config.DefaultIPGateway, ", ")
			myNetworkAdapter.DNSServers = strings.Join(config.DNSServerSearchOrder, ", ")
			myNetworkAdapter.DNSDomain = config.DNSDomain
			myNetworkAdapter.DHCPEnabled = config.DHCPEnabled
			if config.DHCPEnabled {
				myNetworkAdapter.DHCPLeaseObtained = config.DHCPLeaseObtained.Local()
				myNetworkAdapter.DHCPLeaseExpired = config.DHCPLeaseExpires.Local()
			}

			adapters = append(adapters, networkAdapterWithInterfaceIndex{
				NetworkAdapter:  myNetworkAdapter,
				interfaceIndex:  v.InterfaceIndex,
				interfaceMetric: config.IPConnectionMetric,
			})
		}
	}

	if preferredInterfaceIndex, ok, err := getDefaultRouteInterfaceIndex(adapters); err != nil {
		log.Printf("[INFO]: could not get the default route interface, adapters will keep their WMI order: %v", err)
	} else if ok {
		movePreferredNetworkAdapterFirst(adapters, preferredInterfaceIndex)
	}

	for _, adapter := range adapters {
		r.NetworkAdapters = append(r.NetworkAdapters, adapter.NetworkAdapter)
	}

	return nil
}

func selectPreferredIPConfig(addresses, subnets []string) (string, string) {
	for i, address := range addresses {
		ip := net.ParseIP(address)
		if ip == nil || ip.To4() == nil || !ip.IsGlobalUnicast() {
			continue
		}
		return address, subnetAt(subnets, i)
	}

	for i, address := range addresses {
		ip := net.ParseIP(address)
		if ip == nil || ip.To4() != nil || !ip.IsGlobalUnicast() {
			continue
		}
		return address, subnetAt(subnets, i)
	}

	if len(addresses) == 0 {
		return "", ""
	}
	return addresses[0], subnetAt(subnets, 0)
}

func subnetAt(subnets []string, index int) string {
	if index >= len(subnets) {
		return ""
	}
	return subnets[index]
}

func getDefaultRouteInterfaceIndex(adapters []networkAdapterWithInterfaceIndex) (uint32, bool, error) {
	routes := []ip4RouteTable{}
	namespace := `root\cimv2`
	query := "SELECT InterfaceIndex, Metric1 FROM Win32_IP4RouteTable WHERE Destination = '0.0.0.0' AND Mask = '0.0.0.0'"

	if err := WMIQueryWithContext(context.Background(), query, &routes, namespace); err != nil {
		return 0, false, err
	}

	if len(routes) == 0 {
		return 0, false, nil
	}

	lowestMetricRoute := lowestMetricDefaultRoute(routes, adapters)

	if lowestMetricRoute.InterfaceIndex < 0 {
		return 0, false, nil
	}

	return uint32(lowestMetricRoute.InterfaceIndex), true, nil
}

func lowestMetricDefaultRoute(routes []ip4RouteTable, adapters []networkAdapterWithInterfaceIndex) ip4RouteTable {
	lowestMetricRoute := routes[0]
	lowestCost := defaultRouteCost(lowestMetricRoute, adapters)
	for _, route := range routes[1:] {
		cost := defaultRouteCost(route, adapters)
		if cost < lowestCost {
			lowestMetricRoute = route
			lowestCost = cost
		}
	}
	return lowestMetricRoute
}

func defaultRouteCost(route ip4RouteTable, adapters []networkAdapterWithInterfaceIndex) int64 {
	cost := int64(route.Metric1)
	for _, adapter := range adapters {
		if route.InterfaceIndex >= 0 && adapter.interfaceIndex == uint32(route.InterfaceIndex) {
			cost += int64(adapter.interfaceMetric)
			break
		}
	}
	return cost
}

func movePreferredNetworkAdapterFirst(adapters []networkAdapterWithInterfaceIndex, interfaceIndex uint32) {
	for i, adapter := range adapters {
		if adapter.interfaceIndex == interfaceIndex {
			adapters[0], adapters[i] = adapters[i], adapters[0]
			return
		}
	}
}
