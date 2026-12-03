//go:build windows

package agent

import (
	"fmt"
	"log"
	"slices"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	openuem_nats "github.com/open-uem/nats"
)

// operationResultCode values from the WU API
// Ref: https://learn.microsoft.com/en-us/windows/win32/api/wuapi/ne-wuapi-operationresultcode
const (
	orcSucceeded           = 2
	orcSucceededWithErrors = 3
)

// installWindowsUpdates downloads and installs pending Windows updates using the
// native Windows Update Agent COM API. If updateIDs is empty, all pending updates
// are installed. Updates are matched by their UpdateID as reported in the pending
// updates enumeration. EULAs are programmatically accepted, the installation never
// reboots the machine by itself.
func installWindowsUpdates(updateIDs []string, debug bool) (results []openuem_nats.WindowsUpdateInstallResult, rebootRequired bool, err error) {
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		return nil, false, fmt.Errorf("could not initialize COM: %v", err)
	}
	defer ole.CoUninitialize()

	unknown, err := oleutil.CreateObject("Microsoft.Update.Session")
	if err != nil {
		return nil, false, fmt.Errorf("could not create update session: %v", err)
	}
	defer unknown.Release()

	session, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return nil, false, fmt.Errorf("could not query update session interface: %v", err)
	}
	defer session.Release()

	searcherVariant, err := oleutil.CallMethod(session, "CreateUpdateSearcher")
	if err != nil {
		return nil, false, fmt.Errorf("could not create update searcher: %v", err)
	}
	searcher := searcherVariant.ToIDispatch()
	defer searcher.Release()

	if debug {
		log.Println("[DEBUG]: searching for pending Windows updates before installation")
	}

	resultVariant, err := oleutil.CallMethod(searcher, "Search", "IsAssigned=1 and IsHidden=0 and IsInstalled=0 and Type='Software'")
	if err != nil {
		return nil, false, fmt.Errorf("could not search for pending updates: %v", err)
	}
	searchResult := resultVariant.ToIDispatch()
	defer searchResult.Release()

	updatesVariant, err := oleutil.GetProperty(searchResult, "Updates")
	if err != nil {
		return nil, false, fmt.Errorf("could not get the updates collection: %v", err)
	}
	updates := updatesVariant.ToIDispatch()
	defer updates.Release()

	countVariant, err := oleutil.GetProperty(updates, "Count")
	if err != nil {
		return nil, false, fmt.Errorf("could not count pending updates: %v", err)
	}
	count := int(countVariant.Val)

	if count == 0 {
		return nil, false, fmt.Errorf("no pending updates found")
	}

	// Create the collection of updates to download and install
	collUnknown, err := oleutil.CreateObject("Microsoft.Update.UpdateColl")
	if err != nil {
		return nil, false, fmt.Errorf("could not create update collection object: %v", err)
	}
	defer collUnknown.Release()

	toInstall, err := collUnknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return nil, false, fmt.Errorf("could not query update collection interface: %v", err)
	}
	defer toInstall.Release()

	type selectedUpdate struct {
		title string
		kb    string
		id    string
	}
	selected := []selectedUpdate{}

	for i := 0; i < count; i++ {
		itemVariant, err := oleutil.CallMethod(updates, "Item", i)
		if err != nil {
			continue
		}
		item := itemVariant.ToIDispatch()
		if item == nil {
			continue
		}

		identityVariant, err := oleutil.GetProperty(item, "Identity")
		if err != nil {
			item.Release()
			continue
		}
		identity := identityVariant.ToIDispatch()
		if identity == nil {
			item.Release()
			continue
		}

		idVariant, err := oleutil.GetProperty(identity, "UpdateID")
		if err != nil {
			identity.Release()
			item.Release()
			continue
		}
		updateID := idVariant.ToString()

		title := ""
		titleVariant, err := oleutil.GetProperty(item, "Title")
		if err == nil {
			title = titleVariant.ToString()
			titleVariant.Clear()
		}

		kb := ""
		kbIDsVariant, err := oleutil.GetProperty(item, "KBArticleIDs")
		if err == nil {
			kbIDs := kbIDsVariant.ToIDispatch()
			if kbIDs != nil {
				kbCountVariant, err := oleutil.GetProperty(kbIDs, "Count")
				if err == nil && kbCountVariant.Val > 0 {
					kbItemVariant, err := oleutil.CallMethod(kbIDs, "Item", 0)
					if err == nil {
						kb = fmt.Sprintf("KB%d", kbItemVariant.Val)
						kbItemVariant.Clear()
					}
				}
				kbIDs.Release()
			}
		}

		if len(updateIDs) > 0 && !slices.Contains(updateIDs, updateID) {
			identity.Release()
			item.Release()
			continue
		}

		// Accept the EULA programmatically if required, the installation is
		// explicitly requested by the administrator from the console
		eulaVariant, err := oleutil.GetProperty(item, "EulaAccepted")
		if err == nil && eulaVariant.Val == 0 {
			if _, err := oleutil.CallMethod(item, "AcceptEula"); err != nil && debug {
				log.Printf("[DEBUG]: could not accept EULA for %s: %v\n", title, err)
			}
		}
		if eulaVariant != nil {
			eulaVariant.Clear()
		}

		if _, err := oleutil.CallMethod(toInstall, "Add", item); err != nil {
			identity.Release()
			item.Release()
			continue
		}

		selected = append(selected, selectedUpdate{title: title, kb: kb, id: updateID})
		identity.Release()
		// item is intentionally not released here, it is owned by the collection now
	}

	if len(selected) == 0 {
		return nil, false, fmt.Errorf("none of the requested updates were found among the pending updates")
	}

	if debug {
		log.Printf("[DEBUG]: downloading %d updates\n", len(selected))
	}

	downloaderVariant, err := oleutil.CallMethod(session, "CreateUpdateDownloader")
	if err != nil {
		return nil, false, fmt.Errorf("could not create update downloader: %v", err)
	}
	downloader := downloaderVariant.ToIDispatch()
	defer downloader.Release()

	if _, err := oleutil.PutProperty(downloader, "Updates", toInstall); err != nil {
		return nil, false, fmt.Errorf("could not assign updates to downloader: %v", err)
	}

	downloadResultVariant, err := oleutil.CallMethod(downloader, "Download")
	if err != nil {
		return nil, false, fmt.Errorf("could not download updates: %v", err)
	}
	downloadResult := downloadResultVariant.ToIDispatch()
	if downloadResult != nil {
		defer downloadResult.Release()
	}

	downloadHResultVariant, err := oleutil.GetProperty(downloadResult, "HResult")
	if err == nil && downloadHResultVariant.Val != 0 {
		return nil, false, fmt.Errorf("could not download updates, HRESULT 0x%X", uint32(downloadHResultVariant.Val))
	}

	if debug {
		log.Printf("[DEBUG]: installing %d updates\n", len(selected))
	}

	installerVariant, err := oleutil.CallMethod(session, "CreateUpdateInstaller")
	if err != nil {
		return nil, false, fmt.Errorf("could not create update installer: %v", err)
	}
	installer := installerVariant.ToIDispatch()
	defer installer.Release()

	if _, err := oleutil.PutProperty(installer, "Updates", toInstall); err != nil {
		return nil, false, fmt.Errorf("could not assign updates to installer: %v", err)
	}

	// ForceQuiet avoids any interactive prompt during the installation
	if _, err := oleutil.PutProperty(installer, "ForceQuiet", true); err != nil && debug {
		log.Printf("[DEBUG]: could not set ForceQuiet on installer: %v\n", err)
	}

	installResultVariant, err := oleutil.CallMethod(installer, "Install")
	if err != nil {
		return nil, false, fmt.Errorf("could not install updates: %v", err)
	}
	installResult := installResultVariant.ToIDispatch()
	defer installResult.Release()

	rebootVariant, err := oleutil.GetProperty(installResult, "RebootRequired")
	if err == nil && rebootVariant.Val != 0 {
		rebootRequired = true
	}

	for i, sel := range selected {
		r := openuem_nats.WindowsUpdateInstallResult{
			UpdateID: sel.id,
			Title:    sel.title,
			KB:       sel.kb,
		}

		updateResultVariant, err := oleutil.CallMethod(installResult, "GetUpdateResult", i)
		if err != nil {
			r.Success = false
			r.Error = fmt.Sprintf("could not retrieve installation result: %v", err)
			results = append(results, r)
			continue
		}
		updateResult := updateResultVariant.ToIDispatch()
		if updateResult == nil {
			r.Success = false
			r.Error = "could not retrieve installation result"
			results = append(results, r)
			continue
		}

		resultCode := int64(0)
		resultCodeVariant, err := oleutil.GetProperty(updateResult, "ResultCode")
		if err == nil {
			resultCode = resultCodeVariant.Val
		}

		hResult := int64(0)
		hResultVariant, err := oleutil.GetProperty(updateResult, "HResult")
		if err == nil {
			hResult = hResultVariant.Val
		}

		if resultCode == orcSucceeded || resultCode == orcSucceededWithErrors {
			r.Success = true
		} else {
			r.Success = false
			r.Error = fmt.Sprintf("installation failed, result code %d, HRESULT 0x%X", resultCode, uint32(hResult))
		}

		results = append(results, r)
		updateResult.Release()
	}

	return results, rebootRequired, nil
}

// isRebootRequiredForWindowsUpdate asks the WU API whether a reboot is pending
func isRebootRequiredForWindowsUpdate() bool {
	unknown, err := oleutil.CreateObject("Microsoft.Update.SystemInfo")
	if err != nil {
		return false
	}
	defer unknown.Release()

	sysinfo, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return false
	}
	defer sysinfo.Release()

	rebootVariant, err := oleutil.GetProperty(sysinfo, "RebootRequired")
	if err != nil {
		return false
	}
	return rebootVariant.Val != 0
}
