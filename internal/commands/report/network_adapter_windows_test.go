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
