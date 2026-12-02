//go:build linux

package report

import "testing"

func TestParseLinuxDefaultRoutesSelectsAllValidRoutes(t *testing.T) {
	output := `default via 10.202.20.1 dev enp0s31f6 proto dhcp src 10.202.23.48 metric 100
default via 10.202.32.1 dev wlp0s20f3 proto dhcp src 10.202.36.111 metric 600
`

	routes := parseLinuxDefaultRoutes(output)
	if len(routes) != 2 {
		t.Fatalf("expected 2 routes, got %d", len(routes))
	}
	if routes[0].gateway != "10.202.20.1" || routes[0].iface != "enp0s31f6" || routes[0].metric != 100 {
		t.Fatalf("unexpected first route: %+v", routes[0])
	}
}

func TestLowestMetricLinuxDefaultRoute(t *testing.T) {
	routes := []linuxDefaultRoute{
		{gateway: "10.202.32.1", iface: "wlp0s20f3", metric: 600},
		{gateway: "10.202.20.1", iface: "enp0s31f6", metric: 100},
	}

	route := lowestMetricLinuxDefaultRoute(routes)
	if route.iface != "enp0s31f6" {
		t.Fatalf("expected enp0s31f6 to be selected, got %s", route.iface)
	}
}

func TestParseLinuxDefaultRoutesIgnoresIncompleteRoutes(t *testing.T) {
	output := `default dev docker0 scope link
not-a-route via 10.0.0.1 dev eth0
`

	routes := parseLinuxDefaultRoutes(output)
	if len(routes) != 0 {
		t.Fatalf("expected incomplete routes to be ignored, got %+v", routes)
	}
}
