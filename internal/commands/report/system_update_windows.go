package report

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"time"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	openuem_nats "github.com/open-uem/nats"
)

// Ref: https://learn.microsoft.com/en-us/windows/win32/api/wuapi/ne-wuapi-automaticupdatesnotificationlevel
type notificationLevel int32

const (
	NOTIFICATION_LEVEL_NOT_CONFIGURED notificationLevel = iota
	NOTIFICATION_LEVEL_DISABLED
	NOTIFICATION_LEVEL_NOTIFY_BEFORE_DOWNLOAD
	NOTIFICATION_LEVEL_NOTIFY_BEFORE_INSTALLATION
	NOTIFICATION_LEVEL_SCHEDULED_INSTALLATION
)

func (r *Report) getSystemUpdateInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: system updates info has been requested")
	}

	// Get information about Windows Update settings

	// TODO 1 (security) get information about what SMB client version is installed
	// Maybe we can query Win32_OptionalFeature and check for \\LOTHLORIEN\root\cimv2:Win32_OptionalFeature.Name="SMB1Protocol-Client" and
	// its install state as this is an optional feature

	// TODO 2 (security) check if firewall is enabled in the three possible domains

	if debug {
		log.Println("[DEBUG]: windows update status info has been requested")
	}
	if err := r.getWindowsUpdateStatusWithCancelContext(); err != nil {
		log.Printf("[ERROR]: could not get windows update status info information from wuapi: %v", err)
		return err
	} else {
		log.Printf("[INFO]: windows update status info has been retrieved from wuapi")
	}

	if debug {
		log.Println("[DEBUG]: windows update dates info has been requested")
	}
	if err := r.getWindowsUpdateDatesWithCancelContext(); err != nil {
		log.Printf("[ERROR]: could not get windows update dates information from wuapi: %v", err)
		return err
	} else {
		log.Printf("[INFO]: windows update dates info has been retrieved from wuapi")
	}

	if debug {
		log.Println("[DEBUG]: windows update pending updates info has been requested")
	}
	if err := r.getPendingUpdatesWithCancelContext(); err != nil {
		log.Printf("[ERROR]: could not get pending updates information from wuapi: %v", err)
		return err
	} else {
		log.Printf("[INFO]: pending updates info has been retrieved from wuapi")
	}

	if debug {
		log.Println("[DEBUG]: windows update history info has been requested")
	}

	if err := r.getUpdatesHistoryWithCancelContext(); err != nil {
		log.Printf("[ERROR]: could not get updates history information from wuapi: %v", err)
		return err
	} else {
		log.Printf("[INFO]: updates history info has been retrieved from wuapi")
	}

	return nil
}

func (r *Report) getWindowsUpdateStatusWithCancelContext() error {
	ctx := context.Background()
	if _, ok := ctx.Deadline(); !ok {
		ctxTimeout, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		ctx = ctxTimeout
	}

	errChan := make(chan error, 1)
	go func() {
		errChan <- withRecover(func() error { return r.newIAutomaticUpdates() })
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-errChan:
		return err
	}

}

func (r *Report) getWindowsUpdateDatesWithCancelContext() error {
	ctx := context.Background()
	if _, ok := ctx.Deadline(); !ok {
		ctxTimeout, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		ctx = ctxTimeout
	}

	errChan := make(chan error, 1)
	go func() {
		errChan <- withRecover(func() error { return r.newIAutomaticUpdate2() })
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-errChan:
		return err
	}
}

func (r *Report) getPendingUpdatesWithCancelContext() error {
	ctx := context.Background()
	if _, ok := ctx.Deadline(); !ok {
		ctxTimeout, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		ctx = ctxTimeout
	}

	errChan := make(chan error, 1)
	go func() {
		errChan <- withRecover(func() error { return r.getPendingUpdates() })
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-errChan:
		return err
	}
}

func (r *Report) getPendingUpdates() error {
	// Get information about pending updates. THIS QUERY IS SLOW
	// Only the number of updates is needed, so the result is read directly with oleutil
	// instead of ceshihao/windowsupdate, which parses every property of every update and
	// panics on unexpected VARIANT types (seen on Windows Servers with pending updates)
	unknown, err := oleutil.CreateObject("Microsoft.Update.Session")
	if err != nil {
		return err
	}
	defer unknown.Release()

	session, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return err
	}
	defer session.Release()

	searcherVariant, err := oleutil.CallMethod(session, "CreateUpdateSearcher")
	if err != nil {
		return err
	}
	searcher := searcherVariant.ToIDispatch()
	defer searcher.Release()

	resultVariant, err := oleutil.CallMethod(searcher, "Search", "IsAssigned=1 and IsHidden=0 and IsInstalled=0 and Type='Software'")
	if err != nil {
		return err
	}
	result := resultVariant.ToIDispatch()
	defer result.Release()

	updatesVariant, err := oleutil.GetProperty(result, "Updates")
	if err != nil {
		return err
	}
	updates := updatesVariant.ToIDispatch()
	defer updates.Release()

	countVariant, err := oleutil.GetProperty(updates, "Count")
	if err != nil {
		return err
	}

	r.SystemUpdate.PendingUpdates = countVariant.Val > 0
	return nil
}

func (r *Report) getUpdatesHistoryWithCancelContext() error {
	ctx := context.Background()
	if _, ok := ctx.Deadline(); !ok {
		ctxTimeout, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		ctx = ctxTimeout
	}

	errChan := make(chan error, 1)
	go func() {
		errChan <- withRecover(func() error { return r.getUpdatesHistory() })
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-errChan:
		return err
	}
}

func (r *Report) getUpdatesHistory() error {
	// The history can have thousands of entries, so it's read directly with oleutil instead of
	// ceshihao/windowsupdate, which never releases the COM objects it creates for each entry
	unknown, err := oleutil.CreateObject("Microsoft.Update.Session")
	if err != nil {
		return err
	}
	defer unknown.Release()

	session, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return err
	}
	defer session.Release()

	searcherVariant, err := oleutil.CallMethod(session, "CreateUpdateSearcher")
	if err != nil {
		return err
	}
	searcher := searcherVariant.ToIDispatch()
	defer searcher.Release()

	totalVariant, err := oleutil.CallMethod(searcher, "GetTotalHistoryCount")
	if err != nil {
		return err
	}

	historyVariant, err := oleutil.CallMethod(searcher, "QueryHistory", int32(0), int32(totalVariant.Val))
	if err != nil {
		return err
	}
	history := historyVariant.ToIDispatch()
	defer history.Release()

	countVariant, err := oleutil.GetProperty(history, "Count")
	if err != nil {
		return err
	}

	updates := []openuem_nats.Update{}
	for i := int32(0); i < int32(countVariant.Val); i++ {
		update, err := getUpdateFromHistory(history, i)
		if err != nil {
			return err
		}
		if update != nil {
			updates = append(updates, *update)
		}
	}
	r.Updates = updates

	return nil
}

// getUpdateFromHistory returns nil if the entry wasn't created by the Windows Update orchestrator or has no date
func getUpdateFromHistory(history *ole.IDispatch, index int32) (*openuem_nats.Update, error) {
	entryVariant, err := oleutil.GetProperty(history, "Item", index)
	if err != nil {
		return nil, err
	}
	entry := entryVariant.ToIDispatch()
	defer entry.Release()

	clientVariant, err := oleutil.GetProperty(entry, "ClientApplicationID")
	if err != nil {
		return nil, err
	}
	defer clientVariant.Clear()
	if clientVariant.ToString() != "MoUpdateOrchestrator" {
		return nil, nil
	}

	date, err := toTimeErr(oleutil.GetProperty(entry, "Date"))
	if err != nil || date == nil {
		return nil, err
	}

	titleVariant, err := oleutil.GetProperty(entry, "Title")
	if err != nil {
		return nil, err
	}
	defer titleVariant.Clear()

	supportURLVariant, err := oleutil.GetProperty(entry, "SupportUrl")
	if err != nil {
		return nil, err
	}
	defer supportURLVariant.Clear()

	return &openuem_nats.Update{
		Title:      titleVariant.ToString(),
		Date:       *date,
		SupportURL: supportURLVariant.ToString(),
	}, nil
}

// withRecover prevents a panic in the Windows Update COM calls (run in their own goroutine)
// from crashing the whole agent service
func withRecover(f func() error) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[ERROR]: recovered from panic in windows update query: %v\n%s", rec, debug.Stack())
			err = fmt.Errorf("panic in windows update query: %v", rec)
		}
	}()
	return f()
}

func getAutomaticUpdatesStatus(notificationLevel int32) string {
	switch notificationLevel {
	case int32(NOTIFICATION_LEVEL_NOT_CONFIGURED):
		return "systemupdate.not_configured"
	case int32(NOTIFICATION_LEVEL_DISABLED):
		return "systemupdate.disabled"
	case int32(NOTIFICATION_LEVEL_NOTIFY_BEFORE_DOWNLOAD):
		return "systemupdate.notify_before_download"
	case int32(NOTIFICATION_LEVEL_NOTIFY_BEFORE_INSTALLATION):
		return "systemupdate.notify_before_installation"
	case int32(NOTIFICATION_LEVEL_SCHEDULED_INSTALLATION):
		return "systemupdate.notify_scheduled_installation"
	}
	return "Unknown"
}

// IAutomaticUpdatesResult contains the read-only properties that describe Automatic Updates.
// https://learn.microsoft.com/en-us/windows/win32/api/wuapi/nn-wuapi-iautomaticupdatesresults
type IAutomaticUpdatesResults struct {
	disp                        *ole.IDispatch
	LastInstallationSuccessDate *time.Time
	LastSearchSuccessDate       *time.Time
}

type IAutomaticUpdatesSettings struct {
	disp              *ole.IDispatch
	NotificationLevel int32
}

func toIAutomaticUpdatesSettings(iAutomaticUpdatesSettingsDisp *ole.IDispatch) (*IAutomaticUpdatesSettings, error) {
	var err error
	iAutomaticUpdatesSettings := &IAutomaticUpdatesSettings{
		disp: iAutomaticUpdatesSettingsDisp,
	}

	if iAutomaticUpdatesSettings.NotificationLevel, err = toInt32Err(oleutil.GetProperty(iAutomaticUpdatesSettingsDisp, "NotificationLevel")); err != nil {
		return nil, err
	}

	return iAutomaticUpdatesSettings, nil
}

func toIAutomaticUpdates(IAutomaticUpdatesDisp *ole.IDispatch) (*IAutomaticUpdatesSettings, error) {
	settingsDisp, err := toIDispatchErr(oleutil.GetProperty(IAutomaticUpdatesDisp, "Settings"))
	if err != nil {
		return nil, err
	}
	return toIAutomaticUpdatesSettings(settingsDisp)
}

func toIAutomaticUpdates2(IAutomaticUpdates2Disp *ole.IDispatch) (*IAutomaticUpdatesResults, error) {
	resultsDisp, err := toIDispatchErr(oleutil.GetProperty(IAutomaticUpdates2Disp, "Results"))
	if err != nil {
		return nil, err
	}
	return toIAutomaticUpdatesResults(resultsDisp)
}

func toIAutomaticUpdatesResults(iAutomaticUpdatesResultsDisp *ole.IDispatch) (*IAutomaticUpdatesResults, error) {
	var err error
	iAutomaticUpdatesResults := &IAutomaticUpdatesResults{
		disp: iAutomaticUpdatesResultsDisp,
	}

	if iAutomaticUpdatesResults.LastInstallationSuccessDate, err = toTimeErr(oleutil.GetProperty(iAutomaticUpdatesResultsDisp, "LastInstallationSuccessDate")); err != nil {
		return nil, err
	}

	if iAutomaticUpdatesResults.LastSearchSuccessDate, err = toTimeErr(oleutil.GetProperty(iAutomaticUpdatesResultsDisp, "LastSearchSuccessDate")); err != nil {
		return nil, err
	}

	return iAutomaticUpdatesResults, nil
}

// NewIAutomaticUpdate2 creates a new IAutomaticUpdates2 interface.
// https://learn.microsoft.com/en-us/windows/win32/api/wuapi/nn-wuapi-iautomaticupdates2
func (r *Report) newIAutomaticUpdate2() error {
	unknown, err := oleutil.CreateObject("Microsoft.Update.AutoUpdate")
	if err != nil {
		return err
	}

	// Ref: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-uamg/e839e7e0-1795-451b-94ef-abacd6cbecac
	iid_iautomaticupdates2 := ole.NewGUID("4A2F5C31-CFD9-410E-B7FB-29A653973A0F")
	disp, err := unknown.QueryInterface(iid_iautomaticupdates2)
	if err != nil {
		return err
	}

	results, err := toIAutomaticUpdates2(disp)
	if err != nil {
		return err
	}

	r.SystemUpdate.LastInstall = results.LastInstallationSuccessDate.Local()
	r.SystemUpdate.LastSearch = results.LastSearchSuccessDate.Local()
	return nil
}

// NewIAutomaticUpdatesSettings creates a new IAutomaticUpdatesSettings interface.
// https://learn.microsoft.com/en-us/windows/win32/api/wuapi/nn-wuapi-iautomaticupdates2
func (r *Report) newIAutomaticUpdates() error {
	unknown, err := oleutil.CreateObject("Microsoft.Update.AutoUpdate")
	if err != nil {
		return err
	}

	// Ref: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-uamg/e839e7e0-1795-451b-94ef-abacd6cbecac
	iidIAutomaticUpdates := ole.NewGUID("673425BF-C082-4C7C-BDFD-569464B8E0CE")
	disp, err := unknown.QueryInterface(iidIAutomaticUpdates)
	if err != nil {
		return err
	}

	settings, err := toIAutomaticUpdates(disp)
	if err != nil {
		return err
	}

	r.SystemUpdate.Status = getAutomaticUpdatesStatus(settings.NotificationLevel)
	return nil
}

func toIDispatchErr(result *ole.VARIANT, err error) (*ole.IDispatch, error) {
	if err != nil {
		return nil, err
	}
	return variantToIDispatch(result), nil
}

func variantToIDispatch(v *ole.VARIANT) *ole.IDispatch {
	value := v.Value()
	if value == nil {
		return nil
	}
	return v.ToIDispatch()
}

func toTimeErr(result *ole.VARIANT, err error) (*time.Time, error) {
	if err != nil {
		return nil, err
	}
	return variantToTime(result), nil
}

func variantToTime(v *ole.VARIANT) *time.Time {
	value := v.Value()
	if value == nil {
		return nil
	}
	valueTime := value.(time.Time)
	return &valueTime
}

func toInt32Err(result *ole.VARIANT, err error) (int32, error) {
	if err != nil {
		return 0, err
	}
	return variantToInt32(result), nil
}

func variantToInt32(v *ole.VARIANT) int32 {
	value := v.Value()
	if value == nil {
		return 0
	}
	return value.(int32)
}
