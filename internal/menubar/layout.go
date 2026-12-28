package menubar

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// HashID computes the stable FNV-1a 32-bit identifier for synthetic macOS 27 item keys.
func HashID(key string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(key); i++ {
		h ^= uint32(key[i])
		h *= 16777619
	}
	if h == 0 {
		return 1
	}
	return h
}

func text(stringsMap map[string]string, key string) string {
	if v, ok := stringsMap[key]; ok && v != "" {
		return v
	}
	return key
}

// IsSystemHost reports whether bundle belongs to Apple's menu-bar system hosts.
func IsSystemHost(bundle string) bool {
	return bundle == "com.apple.MenuBarAgent" ||
		bundle == "com.apple.controlcenter" ||
		bundle == "com.apple.systemuiserver" ||
		bundle == "com.apple.campo"
}

// SystemItemID maps Apple menu-bar bundle & AX identifier to macOS 27 Assessment Mode system IDs.
func SystemItemID(bundle, identifier string) int {
	if bundle == "com.apple.TextInputMenuAgent" {
		return 4
	}
	if !IsSystemHost(bundle) || identifier == "" {
		return -1
	}
	low := strings.ToLower(identifier)
	switch {
	case low == "bentobox" || strings.HasPrefix(low, "bentobox-") || low == "primarybentobox" ||
		strings.HasSuffix(low, ".primarybentobox") || strings.HasSuffix(low, ".bentobox") || strings.HasSuffix(low, ".controlcenter"):
		return 8
	case low == "battery" || strings.HasSuffix(low, ".battery"):
		return 0
	case low == "bluetooth" || strings.HasSuffix(low, ".bluetooth"):
		return 1
	case low == "clock" || strings.HasSuffix(low, ".clock"):
		return 2
	case low == "display" || low == "displays" || strings.HasSuffix(low, ".display") || strings.HasSuffix(low, ".displays"):
		return 3
	case low == "textinput" || low == "keyboard" || strings.HasSuffix(low, ".textinput") || strings.HasSuffix(low, ".keyboard"):
		return 4
	case low == "sound" || low == "volume" || strings.HasSuffix(low, ".sound") || strings.HasSuffix(low, ".volume"):
		return 5
	case low == "wifi" || strings.HasSuffix(low, ".wifi"):
		return 6
	case low == "screenmirroring" || low == "screen-mirroring" || strings.HasSuffix(low, ".screen-mirroring") || strings.HasSuffix(low, ".screenmirroring"):
		return 7
	default:
		return -1
	}
}

// SystemItemNameKey returns the localization catalog key for a macOS 27 system item ID.
func SystemItemNameKey(sysID int) string {
	switch sysID {
	case 0:
		return "电池"
	case 1:
		return "蓝牙"
	case 2:
		return "时钟"
	case 3:
		return "显示器"
	case 4:
		return "输入源"
	case 5:
		return "声音"
	case 6:
		return "Wi-Fi"
	case 7:
		return "屏幕镜像"
	case 8:
		return "控制中心"
	default:
		return "系统"
	}
}

// IsOverflowIndicator reports whether an AX slot is macOS 27's overflow chevron button.
func IsOverflowIndicator(bundle, ident, title, desc string) bool {
	lowID := strings.ToLower(ident)
	if strings.Contains(lowID, "overflow-indicator") || strings.Contains(lowID, "overflowindicator") {
		return true
	}
	if bundle != "com.apple.MenuBarAgent" && bundle != "com.apple.controlcenter" {
		return false
	}
	if title == "«" || title == "»" {
		return true
	}
	lowDesc := strings.ToLower(desc)
	return strings.Contains(lowDesc, "hidden menu bar items") ||
		strings.Contains(lowDesc, "overflow") ||
		strings.Contains(desc, "隐藏的菜单栏项目")
}

// IsMovable reports whether a WindowServer status item can be moved by Command-drag.
func IsMovable(bundle, rawName string) bool {
	if bundle == "com.apple.controlcenter" {
		if rawName == "Clock" || rawName == "BentoBox" || strings.HasPrefix(rawName, "BentoBox-") || rawName == "Control Center" {
			return false
		}
	}
	if bundle == "com.apple.systemuiserver" && rawName == "Siri" {
		return false
	}
	return true
}

// TrailingFixedIndex returns the first index of the trailing run of non-movable system items.
func TrailingFixedIndex(items []Item) int {
	index := len(items)
	for index > 0 && !items[index-1].Movable {
		index--
	}
	return index
}

func slotBoundsOf(slot RawAgentSlot) Rect {
	if slot.HasSlotBounds {
		return slot.SlotBounds
	}
	return slot.Rect
}

// FilterAndTagAgentSlots removes the macOS 27 overflow indicator, deduplicates visible
// duplicate AX presentations, and tags slots behind the chevron or overlapping peers.
func FilterAndTagAgentSlots(raw []RawAgentSlot) []RawAgentSlot {
	if len(raw) == 0 {
		return nil
	}
	overflowEdge := -math.MaxFloat64
	kept := make([]RawAgentSlot, 0, len(raw))
	for _, slot := range raw {
		if IsOverflowIndicator(slot.Bundle, slot.Identifier, slot.Title, slot.Desc) {
			if edge := slotBoundsOf(slot).MaxX(); edge > overflowEdge {
				overflowEdge = edge
			}
			continue
		}
		kept = append(kept, slot)
	}
	behindChevron := func(slot RawAgentSlot) bool {
		return slotBoundsOf(slot).MinX() < overflowEdge
	}

	// Accessibility may expose two presentations of one status button.
	// Preserve overlapping overflow entries, which can represent separate items.
	distinct := make([]RawAgentSlot, 0, len(kept))
	for _, slot := range kept {
		f := slot.Rect
		duplicate := false
		if !behindChevron(slot) && slot.PID > 0 && slot.Bundle != "" && f.Width > 0 && f.Height > 0 {
			for _, prev := range distinct {
				if slot.PID != prev.PID || slot.Bundle != prev.Bundle {
					continue
				}
				if slot.Identifier != "" && prev.Identifier != "" && slot.Identifier != prev.Identifier {
					continue
				}
				p := prev.Rect
				if math.Abs(f.X-p.X) < 1 && math.Abs(f.Y-p.Y) < 1 &&
					math.Abs(f.Width-p.Width) < 1 && math.Abs(f.Height-p.Height) < 1 {
					duplicate = true
					break
				}
			}
		}
		if !duplicate {
			distinct = append(distinct, slot)
		}
	}

	tagged := make([]RawAgentSlot, len(distinct))
	copy(tagged, distinct)
	for i := range tagged {
		f := tagged[i].Rect
		overflowed := behindChevron(tagged[i])
		if !overflowed && f.Width > 0 {
			for j := range tagged {
				if i == j {
					continue
				}
				o := tagged[j].Rect
				if math.Abs(f.Y-o.Y) > 12.0 || o.Width <= 0 {
					continue
				}
				overlap := math.Min(f.MaxX(), o.MaxX()) - math.Max(f.MinX(), o.MinX())
				if overlap > math.Min(f.Width, o.Width)*0.4 {
					overflowed = true
					break
				}
			}
		}
		if overflowed {
			tagged[i].Overflowed = true
		}
	}
	return tagged
}

// MatchOwnSlot finds the AX slot corresponding to one of RockshinOps' own status items.
func MatchOwnSlot(own OwnStatusItem, ownPID int, slots []RawAgentSlot) *RawAgentSlot {
	if !own.Visible {
		return nil
	}
	var match *RawAgentSlot
	for i := range slots {
		slot := &slots[i]
		if slot.PID != ownPID {
			continue
		}
		if slot.Identifier == own.AutosaveName {
			return slot
		}
		if slot.Identifier != "" || own.Frame.Empty() {
			continue
		}
		if math.Abs(slot.Rect.MidX()-own.Frame.MidX()) < 1 && math.Abs(slot.Rect.Width-own.Frame.Width) < 1 {
			match = slot
		}
	}
	return match
}

// ClassifyWindowServerItems transforms a raw macOS 15/26 WindowServer snapshot into sorted Items.
// axExtras is invoked lazily at most once on macOS 26 when Control Center attribution fallback is needed.
func ClassifyWindowServerItems(
	snap WindowServerSnapshot,
	axExtras func() []AXExtra,
	images map[ItemIdentity]string,
	togglePNG string,
	stringsMap map[string]string,
) []Item {
	hiddenEdge := -math.MaxFloat64
	alwaysEdge := -math.MaxFloat64
	for _, w := range snap.Windows {
		if snap.DividerWindowID != 0 && w.ID == snap.DividerWindowID {
			hiddenEdge = w.Bounds.MaxX()
		}
		if snap.HasAlways && snap.AlwaysWindowID != 0 && w.ID == snap.AlwaysWindowID {
			alwaysEdge = w.Bounds.MaxX()
		}
	}

	var maxScreenWidth float64
	for _, s := range snap.Screens {
		if s.Width > maxScreenWidth {
			maxScreenWidth = s.Width
		}
	}

	var extrasLoaded bool
	var extras []AXExtra

	hasDividerScreen := snap.DividerScreenIndex >= 0 && snap.DividerScreenIndex < len(snap.Screens)
	var dividerScreen Rect
	if hasDividerScreen {
		dividerScreen = snap.Screens[snap.DividerScreenIndex]
	}

	items := make([]Item, 0, len(snap.Windows))
	for _, w := range snap.Windows {
		r := w.Bounds
		if w.Layer != snap.StatusWindowLevel || r.Width <= 0 || r.Width > maxScreenWidth/2 || r.Height > 64 {
			continue
		}
		if (snap.DividerWindowID != 0 && w.ID == snap.DividerWindowID) ||
			(snap.AlwaysWindowID != 0 && w.ID == snap.AlwaysWindowID) {
			continue
		}
		cocoaY := snap.PrimaryScreenMaxY - r.MidY()
		atMenuBar := false
		for _, display := range snap.Screens {
			if math.Abs(cocoaY-(display.MaxY()-r.Height/2)) < 4 {
				atMenuBar = true
				break
			}
		}
		if !atMenuBar {
			continue
		}
		// WindowServer gives secondary-display replicas an explicitly empty title.
		// A missing title (!HasRawName) is permission-redacted; keep it, and keep offscreen real items.
		if w.HasRawName && w.RawName == "" {
			continue
		}
		if snap.ToggleWindowID != 0 && w.ID == snap.ToggleWindowID && w.PID == snap.OwnPID {
			items = append(items, Item{
				ID:      w.ID,
				PID:     w.PID,
				Name:    text(stringsMap, "展开或收起隐藏图标"),
				Owner:   "RockshinOps",
				Section: "visible",
				Image:   togglePNG,
				X:       r.X,
				Width:   r.Width,
				Movable: true,
				Own:     true,
				Toggle:  true,
				Live:    true,
			})
			continue
		}
		name := w.RawName
		if strings.HasPrefix(name, "RockshinOps.MenuBar.") {
			continue
		}
		owner := w.OwnerName
		bundle := w.BundleID
		if snap.IsMacOS26 && bundle == "com.apple.controlcenter" && (w.RawName == "" || strings.HasPrefix(w.RawName, "Item-")) {
			if !extrasLoaded && axExtras != nil {
				extras = axExtras()
				extrasLoaded = true
			}
			for _, ax := range extras {
				if math.Abs(ax.X-r.X) <= 3.0 && math.Abs(ax.Y-r.Y) <= 8.0 {
					if ax.Owner != "" {
						owner = ax.Owner
					}
					if ax.Title != "" {
						name = ax.Title
					} else {
						name = owner
					}
					break
				}
			}
		}
		controlCenterBento := bundle == "com.apple.controlcenter" && (w.RawName == "BentoBox" || strings.HasPrefix(w.RawName, "BentoBox-"))
		if name == "" || strings.HasPrefix(name, "Item-") || (controlCenterBento && owner != "") {
			name = owner
		}
		section := "visible"
		// A window ordered offscreen may have the same X as an icon on a left-hand display.
		sameDisplay := hasDividerScreen &&
			math.Abs(cocoaY-(dividerScreen.MaxY()-r.Height/2)) < 4 &&
			(!w.OnScreen || r.MidX() >= dividerScreen.MinX()) &&
			r.MidX() <= dividerScreen.MaxX()
		if snap.HasControl && sameDisplay && r.MidX() < hiddenEdge {
			section = "hidden"
		}
		if snap.HasAlways && sameDisplay && r.MidX() < alwaysEdge {
			section = "alwaysHidden"
		}
		items = append(items, Item{
			ID:      w.ID,
			PID:     w.PID,
			Name:    name,
			Owner:   owner,
			Section: section,
			Image:   images[ItemIdentity{ID: w.ID, PID: w.PID}],
			X:       r.X,
			Width:   r.Width,
			Movable: IsMovable(bundle, w.RawName),
			Live:    true,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].X < items[j].X
	})
	return items
}

type priorKey struct {
	groupKey   string
	pid        int
	elementKey string
}

// agentSiblingMissLimit is how many consecutive live-group scans may miss a saved sibling before it
// is treated as removed by its app rather than as a partial AX scan.
const agentSiblingMissLimit = 3

// ReconcileAgentCache updates cache in place from a macOS 27 AgentSnapshot, prunes vanished items,
// reconstructs concealed items from saved layout on restart, and returns sorted Items, pruned identities
// and the saved order keys of siblings their app no longer shows (the caller drops them from the layout).
func ReconcileAgentCache(
	cache map[string]*AgentEntry,
	snap AgentSnapshot,
	layout LayoutData,
	alwaysEnabled bool,
	images map[ItemIdentity]string,
	togglePNG string,
	stringsMap map[string]string,
) ([]Item, []ItemIdentity, []string) {
	slots := FilterAndTagAgentSlots(snap.Slots)
	ownBundle := snap.OwnBundleID
	toggleLabel := text(stringsMap, "展开或收起隐藏图标")
	ccOwner := snap.ControlCenterOwner
	if ccOwner == "" {
		ccOwner = text(stringsMap, "控制中心")
	}

	runningByBundle := make(map[string]RunningApp, len(snap.RunningApps))
	runningByPID := make(map[int]RunningApp, len(snap.RunningApps))
	for _, app := range snap.RunningApps {
		runningByPID[app.PID] = app
		if app.BundleID != "" {
			if _, exists := runningByBundle[app.BundleID]; !exists {
				runningByBundle[app.BundleID] = app
			}
		}
	}

	seenKeys := make(map[string]bool)
	liveGroups := make(map[string]bool)
	priorKeys := make(map[priorKey]string)
	for _, entry := range cache {
		if entry.ElementKey != "" && entry.SysID < 0 {
			priorKeys[priorKey{groupKey: entry.GroupKey, pid: entry.PID, elementKey: entry.ElementKey}] = entry.ItemKey
		}
	}

	hasOwnMetrics := false
	for _, own := range snap.OwnItems {
		if !own.Toggle {
			hasOwnMetrics = true
		}
		key := "own:" + own.AutosaveName
		slot := MatchOwnSlot(own, snap.OwnPID, slots)
		frame := own.Frame
		if slot != nil {
			frame = slot.Rect
		}
		if own.Toggle && frame.Empty() {
			continue
		}
		seenKeys[key] = true
		entry := cache[key]
		if entry == nil {
			entry = &AgentEntry{}
			cache[key] = entry
		}
		entry.ID = HashID(key)
		entry.PID = snap.OwnPID
		entry.Bundle = ownBundle
		entry.GroupKey = key
		entry.ItemKey = key
		entry.SysID = -1
		entry.Toggle = own.Toggle
		if own.Toggle {
			entry.Name = toggleLabel
		} else if own.ToolTip != "" {
			entry.Name = own.ToolTip
		} else {
			entry.Name = own.AutosaveName
		}
		entry.Owner = "RockshinOps"
		entry.Rect = frame
		if slot != nil {
			entry.Live = true
			entry.Overflowed = slot.Overflowed
			entry.HasSlotBounds = slot.HasSlotBounds
			entry.SlotBounds = slot.SlotBounds
		} else {
			entry.Live = false
			entry.Overflowed = false
			entry.HasSlotBounds = false
			entry.SlotBounds = Rect{}
		}
		entry.Movable = true
		entry.OwnID = own.AutosaveName
		entry.Placeholder = false
		entry.ElementHandle = 0
		entry.ElementKey = ""

		ident := ItemIdentity{ID: entry.ID, PID: entry.PID}
		if own.Toggle && togglePNG != "" {
			images[ident] = togglePNG
		} else if !own.Toggle && own.ImagePNG != "" {
			images[ident] = own.ImagePNG
		}
	}

	var replacedPruned []ItemIdentity

	for _, slot := range slots {
		isOwn := slot.PID == snap.OwnPID || (ownBundle != "" && slot.Bundle == ownBundle)
		otherCopy := !isOwn && (slot.Bundle == "dev.rockshinops.desktop" || slot.Bundle == "dev.rockshinops.desktop.dev")
		if otherCopy {
			continue
		}
		if isOwn && hasOwnMetrics {
			continue
		}
		isOwnToggle := isOwn && (slot.Identifier == "RockshinOps.MenuBar.Toggle" ||
			(toggleLabel != "" && (strings.Contains(slot.Desc, toggleLabel) || strings.Contains(slot.Title, toggleLabel))) ||
			(snap.HasControlWindow && math.Abs(slot.Rect.X-snap.ControlX) <= 2.0))
		if isOwnToggle {
			continue
		}

		sysID := SystemItemID(slot.Bundle, slot.Identifier)
		var groupKey string
		switch {
		case sysID >= 0:
			groupKey = fmt.Sprintf("sys:%d", sysID)
		case slot.Bundle != "":
			groupKey = "app:" + slot.Bundle
		default:
			groupKey = fmt.Sprintf("pid:%d", slot.PID)
		}
		liveGroups[groupKey] = true

		itemKey := groupKey
		if sysID < 0 {
			named := slot.Identifier != "" && !strings.HasPrefix(slot.Identifier, "Item-")
			base := groupKey
			if named {
				base = groupKey + "::" + slot.Identifier
			}
			prev := ""
			if slot.ElementKey != "" {
				prev = priorKeys[priorKey{groupKey: groupKey, pid: slot.PID, elementKey: slot.ElementKey}]
			}
			switch {
			case prev != "":
				itemKey = prev
			case named:
				itemKey = base
			default:
				itemKey = base + "::0"
			}
			suffix := 1
			for seenKeys[itemKey] || (cache[itemKey] != nil && cache[itemKey].ElementKey != "" && slot.ElementKey != "" && cache[itemKey].ElementKey != slot.ElementKey) {
				itemKey = fmt.Sprintf("%s::%d", base, suffix)
				suffix++
			}
		}
		seenKeys[itemKey] = true

		movable := !isOwn && sysID != 2 && sysID != 8 && !(IsSystemHost(slot.Bundle) && sysID < 0)
		var name string
		switch {
		case sysID == 8:
			name = ccOwner
		case slot.Desc != "" && !strings.HasPrefix(slot.Desc, "Item-"):
			name = slot.Desc
		case slot.Title != "" && !strings.HasPrefix(slot.Title, "Item-"):
			name = slot.Title
		case sysID >= 0:
			name = text(stringsMap, SystemItemNameKey(sysID))
		case slot.Owner != "":
			name = slot.Owner
		default:
			name = slot.Bundle
		}
		owner := slot.Owner
		if owner == "" {
			if sysID >= 0 {
				owner = ccOwner
			} else {
				owner = name
			}
		}

		entry := cache[itemKey]
		if entry == nil {
			entry = &AgentEntry{}
			cache[itemKey] = entry
		}
		rect := slot.Rect
		if rect.Width <= 0 {
			rect.Width = 24
		}
		if rect.Height <= 0 {
			rect.Height = 24
		}
		nextID := HashID(itemKey)
		if entry.ID != 0 && (entry.ID != nextID || entry.PID != slot.PID) {
			replacedPruned = append(replacedPruned, ItemIdentity{ID: entry.ID, PID: entry.PID})
		}
		entry.ID = nextID
		entry.PID = slot.PID
		entry.Bundle = slot.Bundle
		entry.GroupKey = groupKey
		entry.ItemKey = itemKey
		entry.SysID = sysID
		entry.Name = name
		entry.Owner = owner
		entry.Rect = rect
		entry.HasSlotBounds = slot.HasSlotBounds
		entry.SlotBounds = slot.SlotBounds
		entry.Movable = movable
		entry.Toggle = false
		entry.OwnID = ""
		entry.Live = true
		entry.Overflowed = slot.Overflowed
		entry.Placeholder = false
		entry.ElementHandle = slot.ElementHandle
		entry.ElementKey = slot.ElementKey
		entry.missedScans = 0
	}

	orderRank := make(map[string]int, len(layout.Order))
	savedButtons := make(map[string][]string)
	matchedGroups := make(map[string]bool)
	for i, key := range layout.Order {
		orderRank[key] = i
		if group, _, ok := strings.Cut(key, "::"); ok {
			savedButtons[group] = append(savedButtons[group], key)
			if seenKeys[key] {
				matchedGroups[group] = true
			}
		}
	}
	var pruneKeys, droppedKeys []string
	for itemKey, entry := range cache {
		if seenKeys[itemKey] {
			continue
		}
		entry.Live = false
		entry.ElementHandle = 0
		entry.ElementKey = ""
		_, ordered := orderRank[itemKey]
		// Retain a missing saved sibling on a partial AX scan, but let a wholly
		// new set of live keys replace stale placeholders after an app update.
		partial := ordered && matchedGroups[entry.GroupKey]
		if partial {
			if entry.missedScans++; entry.missedScans >= agentSiblingMissLimit {
				droppedKeys = append(droppedKeys, itemKey)
				pruneKeys = append(pruneKeys, itemKey)
				continue
			}
		}
		if strings.HasPrefix(entry.GroupKey, "own:") || (liveGroups[entry.GroupKey] && !partial) {
			pruneKeys = append(pruneKeys, itemKey)
			continue
		}
		saved := layout.Sections[entry.GroupKey]
		if saved == "" {
			saved = "visible"
		}
		concealed := saved != "visible"
		if concealed && entry.SysID >= 0 {
			if entry.Placeholder {
				entry.Name = text(stringsMap, SystemItemNameKey(entry.SysID))
			}
			continue
		}
		if concealed && entry.Bundle != "" {
			app, ok := runningByPID[entry.PID]
			if !ok || app.BundleID != entry.Bundle {
				app, ok = runningByBundle[entry.Bundle]
			}
			if ok {
				if entry.ID != 0 && entry.PID != app.PID {
					replacedPruned = append(replacedPruned, ItemIdentity{ID: entry.ID, PID: entry.PID})
				}
				entry.PID = app.PID
				if app.LocalizedName != "" {
					entry.Owner = app.LocalizedName
				}
				continue
			}
		}
		pruneKeys = append(pruneKeys, itemKey)
	}

	pruned := replacedPruned
	for _, key := range pruneKeys {
		entry := cache[key]
		pruned = append(pruned, ItemIdentity{ID: entry.ID, PID: entry.PID})
		delete(cache, key)
	}

	// Reconstruct concealed items from saved layout on restart so the Layout editor & Panel show them immediately.
	cachedGroups := make(map[string]bool, len(cache))
	for _, entry := range cache {
		cachedGroups[entry.GroupKey] = true
	}
	for groupKey, section := range layout.Sections {
		if section == "visible" || (cachedGroups[groupKey] && !matchedGroups[groupKey]) {
			continue
		}
		if strings.HasPrefix(groupKey, "app:") {
			bundle := strings.TrimPrefix(groupKey, "app:")
			if bundle == "" || bundle == ownBundle {
				continue
			}
			app, ok := runningByBundle[bundle]
			if !ok {
				continue
			}
			owner := app.LocalizedName
			if owner == "" {
				owner = bundle
			}
			keys := savedButtons[groupKey]
			if len(keys) == 0 {
				keys = []string{groupKey + "::0"}
			}
			for _, key := range keys {
				if cache[key] != nil || slices.Contains(droppedKeys, key) {
					continue
				}
				cache[key] = &AgentEntry{
					ID: HashID(key), PID: app.PID, Bundle: bundle, GroupKey: groupKey, ItemKey: key,
					SysID: -1, Name: owner, Owner: owner, Placeholder: true, Movable: true,
				}
			}
		} else if strings.HasPrefix(groupKey, "sys:") {
			sysID, err := strconv.Atoi(strings.TrimPrefix(groupKey, "sys:"))
			if err != nil || sysID < 0 || sysID > 8 || sysID == 2 || sysID == 8 {
				continue
			}
			name := text(stringsMap, SystemItemNameKey(sysID))
			cache[groupKey] = &AgentEntry{
				ID:          HashID(groupKey),
				PID:         0,
				Bundle:      "com.apple.MenuBarAgent",
				GroupKey:    groupKey,
				ItemKey:     groupKey,
				SysID:       sysID,
				Name:        name,
				Owner:       ccOwner,
				Placeholder: true,
				Movable:     true,
				Live:        false,
			}
		}
	}

	entries := make([]*AgentEntry, 0, len(cache))
	for _, entry := range cache {
		if entry.SysID == 4 && snap.InputSourceName != "" {
			entry.Name = snap.InputSourceName
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Movable != b.Movable {
			return a.Movable
		}
		// Saved panel positions have no authority over the physical menu bar.
		ra, hasA := orderRank[a.ItemKey]
		if layout.Sections[a.GroupKey] == "" {
			hasA = false
		}
		rb, hasB := orderRank[b.ItemKey]
		if layout.Sections[b.GroupKey] == "" {
			hasB = false
		}
		if hasA && hasB && ra != rb {
			return ra < rb
		}
		if hasA != hasB {
			return hasA
		}
		if a.Rect.X != b.Rect.X {
			return a.Rect.X < b.Rect.X
		}
		return a.ItemKey < b.ItemKey
	})

	items := make([]Item, 0, len(entries))
	for _, entry := range entries {
		section := "visible"
		if entry.Movable && !entry.Toggle {
			if saved := layout.Sections[entry.GroupKey]; saved != "" {
				section = saved
			}
		}
		if !alwaysEnabled && section == "alwaysHidden" {
			section = "hidden"
		}
		items = append(items, Item{
			ID:      entry.ID,
			PID:     entry.PID,
			Name:    entry.Name,
			Owner:   entry.Owner,
			Section: section,
			Image:   images[ItemIdentity{ID: entry.ID, PID: entry.PID}],
			X:       entry.Rect.X,
			Width:   entry.Rect.Width,
			Movable: entry.Movable,
			Own:     entry.OwnID != "",
			Toggle:  entry.Toggle,
			Live:    entry.Live,
		})
	}
	return items, pruned, droppedKeys
}

// BuildAssessmentPlan calculates the macOS 27 Assessment Mode allowlist and own-item visibility.
func BuildAssessmentPlan(
	controlActive, expanded, showingAll, alwaysEnabled bool,
	tempGroupKey string,
	sections map[string]string,
	ownBundle string,
	duplicateCopyConflict bool,
	runningApps []RunningApp,
	ownAutosaveNames []string,
	cache map[string]*AgentEntry,
) AssessmentPlan {
	ownVis := make(map[string]bool, len(ownAutosaveNames))
	for _, name := range ownAutosaveNames {
		key := "own:" + name
		section := sections[key]
		if section == "" {
			section = "visible"
		}
		temporary := tempGroupKey != "" && tempGroupKey == key
		hidden := controlActive && !showingAll && !temporary &&
			((section == "hidden" && !expanded) ||
				(section == "alwaysHidden" && (alwaysEnabled || !expanded)))
		ownVis[name] = !hidden
	}

	if !controlActive || showingAll {
		return AssessmentPlan{Active: false, OwnVisibility: ownVis}
	}

	hideHidden := !expanded
	hideAlways := alwaysEnabled && !showingAll
	concealedBundles := make(map[string]bool)
	concealedSystem := make(map[int]bool)

	for groupKey, section := range sections {
		if tempGroupKey != "" && tempGroupKey == groupKey {
			continue
		}
		conceal := (hideHidden && section == "hidden") ||
			(hideAlways && section == "alwaysHidden") ||
			(!alwaysEnabled && hideHidden && section == "alwaysHidden")
		if !conceal {
			continue
		}
		if strings.HasPrefix(groupKey, "app:") {
			bundle := strings.TrimPrefix(groupKey, "app:")
			if bundle != "" && bundle != ownBundle {
				concealedBundles[bundle] = true
			}
		} else if strings.HasPrefix(groupKey, "sys:") {
			sysID, err := strconv.Atoi(strings.TrimPrefix(groupKey, "sys:"))
			if err == nil && sysID >= 0 && sysID <= 8 && sysID != 2 && sysID != 8 {
				concealedSystem[sysID] = true
			}
		}
	}

	if len(concealedBundles) == 0 && len(concealedSystem) == 0 {
		return AssessmentPlan{Active: false, OwnVisibility: ownVis}
	}
	if duplicateCopyConflict {
		return AssessmentPlan{Active: false, OwnVisibility: ownVis, DuplicateCopyConflict: true}
	}

	allowedSet := map[string]bool{
		"com.apple.campo":     true,
		"com.apple.Spotlight": true,
	}
	if ownBundle != "" {
		allowedSet[ownBundle] = true
	}
	for _, app := range runningApps {
		b := app.BundleID
		if b == "" {
			continue
		}
		if b == "com.apple.TextInputMenuAgent" && concealedSystem[4] {
			continue
		}
		if !concealedBundles[b] {
			allowedSet[b] = true
		}
	}
	for _, entry := range cache {
		b := entry.Bundle
		if b == "" || b == "com.apple.MenuBarAgent" {
			continue
		}
		if b == "com.apple.TextInputMenuAgent" && concealedSystem[4] {
			continue
		}
		if !concealedBundles[b] {
			allowedSet[b] = true
		}
	}

	allowedBundles := make([]string, 0, len(allowedSet))
	for b := range allowedSet {
		allowedBundles = append(allowedBundles, b)
	}
	sort.Strings(allowedBundles)

	allowedSystem := make([]int, 0, 9)
	for i := 0; i <= 8; i++ {
		if !concealedSystem[i] {
			allowedSystem = append(allowedSystem, i)
		}
	}
	return AssessmentPlan{
		Active:         true,
		AllowedSystem:  allowedSystem,
		AllowedBundles: allowedBundles,
		OwnVisibility:  ownVis,
	}
}

// ValidateMoveRestriction checks item-level restrictions before moving to section.
func ValidateMoveRestriction(item *Item, section string, stringsMap map[string]string) string {
	if item == nil {
		return text(stringsMap, "此图标已不在当前菜单栏中，请重新选择。")
	}
	if !item.Movable {
		return text(stringsMap, "此系统图标位置固定，无法移动。")
	}
	if item.Toggle && section != "visible" {
		return text(stringsMap, "展开按钮只能在可见区内移动。")
	}
	return ""
}

// PlanWindowServerMove validates a macOS 15/26 move and computes the exact Command-drag gesture endpoints.
func PlanWindowServerMove(
	items []Item,
	windows []RawWindow,
	req MoveRequest,
	dividerWID, alwaysWID uint32,
	stringsMap map[string]string,
) (WindowMovePlan, string) {
	var selected, before *Item
	var sectionItems []Item
	for i := range items {
		it := &items[i]
		if it.ID == req.ID && it.PID == req.PID {
			selected = it
		}
		if it.Section != req.Section {
			continue
		}
		if it.ID == req.Before && it.PID == req.BeforePID {
			before = it
		}
		if it.ID != req.ID {
			sectionItems = append(sectionItems, *it)
		}
	}
	if errText := ValidateMoveRestriction(selected, req.Section, stringsMap); errText != "" {
		return WindowMovePlan{}, errText
	}
	if req.Before != 0 && before == nil {
		return WindowMovePlan{}, text(stringsMap, "目标位置已变化，请重新选择。")
	}
	fixedStart := TrailingFixedIndex(sectionItems)
	if before != nil {
		beforeIdx := -1
		for i := range sectionItems {
			if sectionItems[i].ID == before.ID && sectionItems[i].PID == before.PID {
				beforeIdx = i
				break
			}
		}
		if beforeIdx > fixedStart {
			return WindowMovePlan{}, text(stringsMap, "无法将图标移动到固定系统图标之后。")
		}
	}
	var last *Item
	if fixedStart > 0 {
		last = &sectionItems[fixedStart-1]
	}
	appendToSection := before == nil && last != nil && (selected.Section == req.Section || req.AtEnd)
	var neighbor *Item
	if before != nil {
		neighbor = before
	} else if appendToSection {
		neighbor = last
	}
	var dest uint32
	if neighbor != nil {
		dest = neighbor.ID
	} else if req.Section == "alwaysHidden" {
		dest = alwaysWID
	} else {
		dest = dividerWID
	}

	var original, destFrame Rect
	var foundDest bool
	for _, w := range windows {
		if w.ID == req.ID {
			original = w.Bounds
		}
		if w.ID == dest {
			destFrame = w.Bounds
			foundDest = true
		}
	}
	if !foundDest || destFrame.Empty() {
		return WindowMovePlan{}, text(stringsMap, "菜单栏分区边界暂不可用，请稍后重试。")
	}
	right := appendToSection || (neighbor == nil && req.Section == "visible")
	targetX := destFrame.MinX()
	if right {
		targetX = destFrame.MaxX()
	}
	return WindowMovePlan{
		WID:      req.ID,
		PID:      req.PID,
		Original: original,
		DestWID:  dest,
		Target:   Point{X: targetX, Y: destFrame.MidY()},
		Append:   appendToSection,
	}, ""
}

// VerifyMove checks whether items now reflect the requested section and neighbor placement.
func VerifyMove(items []Item, req MoveRequest, appendToSection bool, stringsMap map[string]string) string {
	var moved, before *Item
	var section []Item
	movedIdx := -1
	beforeIdx := -1
	for i := range items {
		it := &items[i]
		if it.ID == req.ID && it.PID == req.PID {
			moved = it
		}
		if it.Section == req.Section {
			if moved != nil && it.ID == req.ID && it.PID == req.PID {
				movedIdx = len(section)
			}
			if req.Before != 0 && it.ID == req.Before && it.PID == req.BeforePID {
				before = it
				beforeIdx = len(section)
			}
			section = append(section, *it)
		}
	}
	unconfirmed := text(stringsMap, "当前菜单栏未能确认图标的新位置，请刷新后查看。")
	if moved == nil {
		return unconfirmed
	}
	if moved.Section != req.Section {
		return text(stringsMap, "macOS 未将图标移入目标分区，请在菜单栏中按住 Command 拖动。")
	}
	if req.Before != 0 && (before == nil || beforeIdx != movedIdx+1) {
		return unconfirmed
	}
	if appendToSection {
		fixedStart := TrailingFixedIndex(section)
		if fixedStart == 0 || movedIdx != fixedStart-1 {
			return unconfirmed
		}
	}
	return ""
}

// BuildConcealedOrder computes the updated saved panel order when moving an item into a concealed section.
func BuildConcealedOrder(items []Item, entryByItem func(Item) *AgentEntry, moved *AgentEntry, beforeItemKey string, layout LayoutData) []string {
	keys := make([]string, 0, len(items))
	present := make(map[string]bool)
	var moving []string
	for _, item := range items {
		e := entryByItem(item)
		if e == nil {
			continue
		}
		present[e.GroupKey] = true
		if e.ItemKey == moved.ItemKey || (item.Section == "visible" && e.GroupKey == moved.GroupKey) {
			moving = append(moving, e.ItemKey)
		} else if item.Section != "visible" {
			keys = append(keys, e.ItemKey)
		}
	}
	// Reordering a running app must not erase the saved buttons of a quit app.
	for i, key := range layout.Order {
		group, _, _ := strings.Cut(key, "::")
		if section := layout.Sections[group]; !present[group] && section != "" && section != "visible" {
			keys = slices.Insert(keys, min(i, len(keys)), key)
		}
	}
	idx := slices.Index(keys, beforeItemKey)
	if idx < 0 {
		idx = len(keys)
	}
	return slices.Insert(keys, idx, moving...)
}

// LiveAgentEntry resolves the live AgentEntry matching original.
// Only a restart placeholder may acquire a different itemKey; never guess between siblings.
func LiveAgentEntry(cache map[string]*AgentEntry, original *AgentEntry) *AgentEntry {
	if original == nil {
		return nil
	}
	match := cache[original.ItemKey]
	if original.Placeholder {
		var peers []*AgentEntry
		for _, entry := range cache {
			if entry.GroupKey == original.GroupKey {
				peers = append(peers, entry)
			}
		}
		if len(peers) == 1 {
			match = peers[0]
		} else {
			// Only a stable, named AX identifier can disambiguate siblings.
			key := strings.TrimPrefix(original.ItemKey, original.GroupKey+"::")
			if _, err := strconv.Atoi(key); err == nil || strings.Contains(key, "::") {
				return nil
			}
		}
	}
	if match == nil || !match.Live || (original.PID != 0 && original.PID != match.PID) {
		return nil
	}
	return match
}

// LeftmostLivePeer returns the physically leftmost live, movable, non-overflowed peer in cache.
func LeftmostLivePeer(cache map[string]*AgentEntry, sourceKey string) *AgentEntry {
	var first *AgentEntry
	for _, entry := range cache {
		if entry.ItemKey == sourceKey || !entry.Live || !entry.Movable || entry.Overflowed || entry.Rect.Empty() {
			continue
		}
		if first == nil || entry.Rect.X < first.Rect.X {
			first = entry
		}
	}
	return first
}

// AgentCaptureRect clamps a slot capture rect to the MenuBarAgent backing window bounds.
func AgentCaptureRect(slotRect, barBounds Rect) Rect {
	if slotRect.Empty() {
		return Rect{}
	}
	if barBounds.Empty() {
		return slotRect
	}
	x0 := math.Max(slotRect.MinX(), barBounds.MinX())
	x1 := math.Min(slotRect.MaxX(), barBounds.MaxX())
	if x1 <= x0 {
		return Rect{}
	}
	return Rect{X: x0, Y: barBounds.Y, Width: x1 - x0, Height: barBounds.Height}
}
