//go:build windows

package report

import "testing"

func TestLowestMetricDefaultRoute(t *testing.T) {
	routes := []ip4RouteTable{
		{InterfaceIndex: 17, Metric1: 9999},
		{InterfaceIndex: 6, Metric1: 10},
		{InterfaceIndex: 8, Metric1: 25},
	}

	route := lowestMetricDefaultRoute(routes, nil)
	if route.InterfaceIndex != 6 {
		t.Fatalf("expected interface 6 to be selected, got %d", route.InterfaceIndex)
	}
}

func TestLowestMetricDefaultRouteIncludesInterfaceMetric(t *testing.T) {
	routes := []ip4RouteTable{
		{InterfaceIndex: 17, Metric1: 10},
		{InterfaceIndex: 6, Metric1: 15},
	}
	adapters := []networkAdapterWithInterfaceIndex{
		{interfaceIndex: 17, interfaceMetric: 9999},
		{interfaceIndex: 6, interfaceMetric: 10},
	}

	route := lowestMetricDefaultRoute(routes, adapters)
	if route.InterfaceIndex != 6 {
		t.Fatalf("expected interface 6 to be selected, got %d", route.InterfaceIndex)
	}
}

func TestMovePreferredNetworkAdapterFirst(t *testing.T) {
	adapters := []networkAdapterWithInterfaceIndex{
		{interfaceIndex: 17},
		{interfaceIndex: 6},
		{interfaceIndex: 8},
	}

	movePreferredNetworkAdapterFirst(adapters, 6)
	if adapters[0].interfaceIndex != 6 {
		t.Fatalf("expected interface 6 first, got %d", adapters[0].interfaceIndex)
	}
}

func TestMovePreferredNetworkAdapterFirstKeepsUnknownOrder(t *testing.T) {
	adapters := []networkAdapterWithInterfaceIndex{
		{interfaceIndex: 17},
		{interfaceIndex: 6},
	}

	movePreferredNetworkAdapterFirst(adapters, 99)
	if adapters[0].interfaceIndex != 17 {
		t.Fatalf("expected adapter order to remain unchanged, got %d", adapters[0].interfaceIndex)
	}
}

func TestSelectPreferredIPConfigPrefersIPv4WhenIPv6IsFirst(t *testing.T) {
	address, subnet := selectPreferredIPConfig(
		[]string{"fe80::77ab:7a33:6329:a54e", "192.168.88.20"},
		[]string{"64", "255.255.255.0"},
	)

	if address != "192.168.88.20" {
		t.Fatalf("expected IPv4 address to be preferred, got %q", address)
	}
	if subnet != "255.255.255.0" {
		t.Fatalf("expected matching IPv4 subnet, got %q", subnet)
	}
}

func TestSelectPreferredIPConfigSkipsLinkLocalIPv4WhenUsableIPv4Exists(t *testing.T) {
	address, subnet := selectPreferredIPConfig(
		[]string{"169.254.10.20", "192.168.88.20"},
		[]string{"255.255.0.0", "255.255.255.0"},
	)

	if address != "192.168.88.20" {
		t.Fatalf("expected usable IPv4 address to be preferred, got %q", address)
	}
	if subnet != "255.255.255.0" {
		t.Fatalf("expected matching IPv4 subnet, got %q", subnet)
	}
}

func TestSelectPreferredIPConfigPrefersGlobalIPv6WhenNoUsableIPv4Exists(t *testing.T) {
	address, subnet := selectPreferredIPConfig(
		[]string{"fe80::77ab:7a33:6329:a54e", "2001:db8::20"},
		[]string{"64", "64"},
	)

	if address != "2001:db8::20" {
		t.Fatalf("expected global IPv6 address to be preferred, got %q", address)
	}
	if subnet != "64" {
		t.Fatalf("expected matching IPv6 subnet, got %q", subnet)
	}
}

func TestSelectPreferredIPConfigFallsBackToFirstWMIEntryWithoutUsableUnicast(t *testing.T) {
	address, subnet := selectPreferredIPConfig(
		[]string{"fe80::77ab:7a33:6329:a54e"},
		[]string{"64"},
	)

	if address != "fe80::77ab:7a33:6329:a54e" {
		t.Fatalf("expected first WMI address fallback, got %q", address)
	}
	if subnet != "64" {
		t.Fatalf("expected first WMI subnet fallback, got %q", subnet)
	}
}
