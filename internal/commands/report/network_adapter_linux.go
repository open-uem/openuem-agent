//go:build linux

package report

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	openuem_nats "github.com/open-uem/nats"
	"github.com/safchain/ethtool"
)

func (r *Report) getNetworkAdaptersInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: network adapters info has been requested")
	}

	err := r.getNetworkAdaptersFromLinux()
	if err != nil {
		log.Printf("[ERROR]: could not get network adapters information from ethtool: %v", err)
		return err
	} else {
		log.Printf("[INFO]: network adapters information has been retrieved from ethtool")
	}
	return nil
}

func (r *Report) getNetworkAdaptersFromLinux() error {
	detectedNICs := []string{}

	physicalAdapters := getPhysicalAdapters()
	virtualAdapters := getVirtualAdapters()

	if len(physicalAdapters) > 0 {
		detectedNICs = append(detectedNICs, physicalAdapters...)
	}

	if len(virtualAdapters) > 0 {
		detectedNICs = append(detectedNICs, virtualAdapters...)
	}

	ethHandle, err := ethtool.NewEthtool()
	if err != nil {
		log.Printf("[ERROR]: could not initialize ethtool, %v\n", err)
		return err
	}
	defer ethHandle.Close()

	ifaces, err := net.Interfaces()
	if err != nil {
		log.Printf("[ERROR]: could not get linux interfaces, %v\n", err)
		return err
	}

	gateway, gwInterface, err := getDefaultGateway()
	if err != nil {
		log.Printf("[ERROR]: could not get default gateway, %v\n", err)
	}

	for _, i := range ifaces {
		myNetworkAdapter := openuem_nats.NetworkAdapter{}
		myNetworkAdapter.Name = i.Name

		if !slices.Contains(detectedNICs, i.Name) {
			continue
		}

		myNetworkAdapter.MACAddress = i.HardwareAddr.String()
		ethSettings, err := ethtool.CmdGetMapped(i.Name)
		if err != nil {
			log.Printf("[INFO]: could not get eth settings using ethtool, %v\n", err)
			myNetworkAdapter.Speed = " - "
		} else {
			speedInBps := ethSettings["Speed"]
			speedInUnits := "Mbps"
			isGbps := speedInBps/1000_000_000 > 0
			if isGbps {
				speedInUnits = "Gbps"
				speedInBps = speedInBps / 1000
			}
			myNetworkAdapter.Speed = fmt.Sprintf("%d %s", speedInBps, speedInUnits)
			myNetworkAdapter.Virtual = slices.Contains(virtualAdapters, i.Name)
		}

		iface, err := net.InterfaceByName(i.Name)
		if err != nil {
			log.Printf("[ERROR]: could not get iface info from name, %v\n", err)
			continue
		}

		addresses, err := iface.Addrs()
		if err != nil {
			log.Printf("[ERROR]: could not get IP addresses assigned to interface, %v\n", err)
			continue
		}

		strAddresses := []string{}
		subnets := []string{}
		for _, a := range addresses {
			ipv4Addr := a.(*net.IPNet).IP.To4()
			if ipv4Addr != nil {
				strAddresses = append(strAddresses, ipv4Addr.String())
				subnetMask := a.(*net.IPNet).Mask
				subnets = append(subnets, fmt.Sprintf("%d.%d.%d.%d", subnetMask[0], subnetMask[1], subnetMask[2], subnetMask[3]))
			}
		}

		myNetworkAdapter.Addresses = strings.Join(strAddresses, ",")
		myNetworkAdapter.Subnet = strings.Join(subnets, ",")
		myNetworkAdapter.DNSServers = getDNSservers()
		myNetworkAdapter.DNSDomain = getDNSDomain()

		if len(strAddresses) > 0 {
			myNetworkAdapter.DHCPEnabled = isDHCPEnabled(strAddresses[0])
		}

		if gwInterface == i.Name {
			myNetworkAdapter.DefaultGateway = gateway
		}

		r.NetworkAdapters = append(r.NetworkAdapters, myNetworkAdapter)
	}

	return nil
}

type linuxDefaultRoute struct {
	gateway string
	iface   string
	metric  int
}

func parseLinuxDefaultRoutes(output string) []linuxDefaultRoute {
	routes := []linuxDefaultRoute{}

	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "default" {
			continue
		}

		route := linuxDefaultRoute{}
		for i := 1; i < len(fields); i++ {
			if i+1 >= len(fields) {
				continue
			}

			switch fields[i] {
			case "via":
				route.gateway = fields[i+1]
				i++
			case "dev":
				route.iface = fields[i+1]
				i++
			case "metric":
				metric, err := strconv.Atoi(fields[i+1])
				if err == nil {
					route.metric = metric
				}
				i++
			}
		}

		if route.gateway != "" && route.iface != "" {
			routes = append(routes, route)
		}
	}

	return routes
}

func lowestMetricLinuxDefaultRoute(routes []linuxDefaultRoute) linuxDefaultRoute {
	lowestMetricRoute := routes[0]
	for _, route := range routes[1:] {
		if route.metric < lowestMetricRoute.metric {
			lowestMetricRoute = route
		}
	}
	return lowestMetricRoute
}

func getDefaultGateway() (string, string, error) {
	out, err := exec.Command("ip", "route", "show", "default").Output()
	if err != nil {
		return "", "", err
	}

	routes := parseLinuxDefaultRoutes(string(out))
	if len(routes) == 0 {
		return "", "", errors.New("could not get default gateway and the interface used to reach it")
	}

	route := lowestMetricLinuxDefaultRoute(routes)
	ipv4 := net.ParseIP(route.gateway)
	if ipv4 == nil {
		return "", "", errors.New("could not parse default gateway IP address")
	}

	return route.gateway, route.iface, nil
}

func getDNSservers() string {
	out, err := exec.Command("resolvectl", "status").Output()
	if err == nil {
		reg := regexp.MustCompile(`DNS Servers: (.*)`)
		matches := reg.FindAllStringSubmatch(string(out), -1)
		for _, v := range matches {
			return v[1]
		}
	}

	file, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		log.Println("[ERROR]: could not read /etc/resolv.conf")
		return ""
	}

	dnsServers := []string{}
	reg := regexp.MustCompile(`nameserver \s*(.*?)\s`)
	matches := reg.FindAllStringSubmatch(string(file), -1)
	for _, v := range matches {
		dnsServers = append(dnsServers, v[1])
	}
	return strings.Join(dnsServers, ",")
}

func isDHCPEnabled(ip string) bool {
	command := fmt.Sprintf("ip -o address | grep %s | grep dynamic | wc -l", ip)
	out, err := exec.Command("bash", "-c", command).Output()
	if err != nil {
		log.Println("[ERROR]: could not check if IP address has been set via DHCP")
		return false
	}

	return strings.TrimSpace(string(out)) == "1"
}

func getDNSDomain() string {
	out, err := exec.Command("hostname", "-d").Output()
	if err != nil {
		log.Println("[ERROR]: could not get the domain")
		return ""
	}

	return strings.TrimSpace(string(out))
}

// Based on code from https://github.com/zcalusic/sysinf
// Copyright © 2016 Zlatko Čalušić
// Use of this source code is governed by an MIT-style license that can be found in the LICENSE file.
// Ref: https://github.com/zcalusic/sysinfo/blob/v1.1.3/network.go#L112
func getPhysicalAdapters() []string {
	adapters := []string{}

	sysClassNet := "/sys/class/net"
	devices, err := os.ReadDir(sysClassNet)
	if err != nil {
		log.Printf("[ERROR]: could not read /sys/class/net directory, reason: %v", err)
		return adapters
	}

	for _, link := range devices {
		fullpath := path.Join(sysClassNet, link.Name())
		dev, err := os.Readlink(fullpath)
		if err != nil {
			continue
		}

		if strings.HasPrefix(dev, "../../devices/virtual/") {
			continue
		}

		adapters = append(adapters, link.Name())
	}
	return adapters
}

// Based on code from https://github.com/zcalusic/sysinf
// Copyright © 2016 Zlatko Čalušić
// Use of this source code is governed by an MIT-style license that can be found in the LICENSE file.
// Ref: https://github.com/zcalusic/sysinfo/blob/v1.1.3/network.go#L112
func getVirtualAdapters() []string {
	adapters := []string{}

	sysClassNet := "/sys/class/net"
	devices, err := os.ReadDir(sysClassNet)
	if err != nil {
		log.Printf("[ERROR]: could not read /sys/class/net directory, reason: %v", err)
		return adapters
	}

	for _, link := range devices {
		fullpath := path.Join(sysClassNet, link.Name())
		dev, err := os.Readlink(fullpath)
		if err != nil {
			log.Printf("[ERROR]: could not read %s link, reason: %v", fullpath, err)
			continue
		}

		if strings.HasPrefix(dev, "../../devices/virtual/") {
			adapters = append(adapters, link.Name())
		}
	}
	return adapters
}
