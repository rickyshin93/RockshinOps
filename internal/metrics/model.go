package metrics

import (
	"time"

	"rockshinops/internal/storage"
)

type CPU struct {
	Usage  float64   `json:"usage"`
	User   float64   `json:"user"`
	System float64   `json:"system"`
	Cores  []float64 `json:"cores"`
	Ready  bool      `json:"ready"`
	Error  string    `json:"error"`
}

type Memory struct {
	Total      uint64 `json:"total"`
	Used       uint64 `json:"used"`
	App        uint64 `json:"app"`
	Wired      uint64 `json:"wired"`
	Compressed uint64 `json:"compressed"`
	Cached     uint64 `json:"cached"`
	Available  uint64 `json:"available"`
	SwapUsed   uint64 `json:"swapUsed"`
	SwapTotal  uint64 `json:"swapTotal"`
	SwapError  string `json:"swapError"`
	Pressure   string `json:"pressure"`
	Error      string `json:"error"`
}

type GPU struct {
	Name      string  `json:"name"`
	Source    string  `json:"source"`
	Usage     float64 `json:"usage"`
	Memory    uint64  `json:"memory"`
	Available bool    `json:"available"`
	Error     string  `json:"error"`
}

type Disk struct {
	CapacityFresh bool           `json:"-"`
	Volume        storage.Volume `json:"volume"`
	CapacityError string         `json:"capacityError"`
	ReadBytes     uint64         `json:"readBytes"`
	WriteBytes    uint64         `json:"writeBytes"`
	ReadRate      float64        `json:"readRate"`
	WriteRate     float64        `json:"writeRate"`
	Ready         bool           `json:"ready"`
	Error         string         `json:"error"`
}

type NetworkInterface struct {
	Name     string  `json:"name"`
	Received uint64  `json:"received"`
	Sent     uint64  `json:"sent"`
	Download float64 `json:"download"`
	Upload   float64 `json:"upload"`
	Up       bool    `json:"up"`
	Included bool    `json:"included"`
	Ready    bool    `json:"ready"`
}

type Network struct {
	Received   uint64             `json:"received"`
	Sent       uint64             `json:"sent"`
	Download   float64            `json:"download"`
	Upload     float64            `json:"upload"`
	Interfaces []NetworkInterface `json:"interfaces"`
	Ready      bool               `json:"ready"`
	Error      string             `json:"error"`
}

type Battery struct {
	Present        bool     `json:"present"`
	Percent        float64  `json:"percent"`
	Charging       bool     `json:"charging"`
	ExternalPower  bool     `json:"externalPower"`
	Minutes        int      `json:"minutes"`
	Health         *float64 `json:"health"`
	Cycles         *int     `json:"cycles"`
	Watts          *float64 `json:"watts"`
	SystemWatts    *float64 `json:"systemWatts"`
	Volts          *float64 `json:"volts"`
	Amps           *float64 `json:"amps"`
	AdapterWatts   *float64 `json:"adapterWatts"`
	InputWatts     *float64 `json:"inputWatts"`
	PowerTelemetry string   `json:"powerTelemetry,omitempty"`
	Temperature    *float64 `json:"temperature"`
	Error          string   `json:"error"`
}

type Process struct {
	Identity   string  `json:"identity"`
	PID        int     `json:"pid"`
	Name       string  `json:"name"`
	Path       string  `json:"path"`
	App        string  `json:"app"`
	CPU        float64 `json:"cpu"`
	CPUReady   bool    `json:"cpuReady"`
	IOReady    bool    `json:"ioReady"`
	IOError    string  `json:"ioError"`
	Memory     uint64  `json:"memory"`
	ReadBytes  uint64  `json:"readBytes"`
	WriteBytes uint64  `json:"writeBytes"`
	ReadRate   float64 `json:"readRate"`
	WriteRate  float64 `json:"writeRate"`
	Threads    int     `json:"threads"`
	UserID     int64   `json:"userId"` // -1 when the OS does not supply a numeric UID.
	Own        bool    `json:"own"`
}

type ProcessList struct {
	Items     []Process `json:"items"`
	Total     int       `json:"total"`
	Skipped   int       `json:"skipped"`
	UpdatedAt time.Time `json:"updatedAt"`
	Error     string    `json:"error"`
}

type AppUsage struct {
	Name      string  `json:"name"`
	Path      string  `json:"path"`
	Processes int     `json:"processes"`
	CPU       float64 `json:"cpu"`
	CPUReady  bool    `json:"cpuReady"`
	Memory    uint64  `json:"memory"`
}

type Snapshot struct {
	Sequence          uint64     `json:"sequence"`
	HistoryGeneration uint64     `json:"historyGeneration"`
	UpdatedAt         time.Time  `json:"updatedAt"`
	CPU               CPU        `json:"cpu"`
	Memory            Memory     `json:"memory"`
	GPU               GPU        `json:"gpu"`
	Disk              Disk       `json:"disk"`
	Network           Network    `json:"network"`
	Battery           Battery    `json:"battery"`
	ProcessUpdatedAt  time.Time  `json:"processUpdatedAt"`
	ProcessCount      int        `json:"processCount"`
	ProcessSkipped    int        `json:"processSkipped"`
	ProcessError      string     `json:"processError"`
	TopCPU            []Process  `json:"topCPU"`
	TopMemory         []AppUsage `json:"topMemory"`
	UptimeSeconds     float64    `json:"uptimeSeconds"`

	// Thermal pressure and power assertions are defined in power.go.
	Sensors         Sensors         `json:"sensors"`
	Thermal         Thermal         `json:"thermal"`
	PowerAssertions PowerAssertions `json:"powerAssertions"`
	LatestTrend     *Trend          `json:"latestTrend,omitempty"`
}

type Trend struct {
	CPUTemperature     *float64  `json:"cpuTemperature"`
	GPUTemperature     *float64  `json:"gpuTemperature"`
	SSDTemperature     *float64  `json:"ssdTemperature"`
	BatteryTemperature *float64  `json:"batteryTemperature"`
	At                 time.Time `json:"at"`
	CPU                *float64  `json:"cpu"`
	Memory             *float64  `json:"memory"`
	GPU                *float64  `json:"gpu"`
	DiskRead           *float64  `json:"diskRead"`
	DiskWrite          *float64  `json:"diskWrite"`
	Download           *float64  `json:"download"`
	Upload             *float64  `json:"upload"`
	Battery            *float64  `json:"battery"`
	Power              *float64  `json:"power"`
}

type Machine struct {
	Name             string `json:"name"`
	OSBuild          string `json:"osBuild"`
	Kernel           string `json:"kernel"`
	SerialNumber     string `json:"serialNumber"`
	PerformanceCores *int   `json:"performanceCores"`
	EfficiencyCores  *int   `json:"efficiencyCores"`
	GPUCores         *int   `json:"gpuCores"`
	Hostname         string `json:"hostname"`
	Model            string `json:"model"`
	Chip             string `json:"chip"`
	OS               string `json:"os"`
	Architecture     string `json:"architecture"`
	LogicalCPUs      int    `json:"logicalCPUs"`
	PhysicalCPUs     int    `json:"physicalCPUs"`
	Memory           uint64 `json:"memory"`
	Platform         string `json:"platform"`
	Error            string `json:"error"`
}

type cpuTicks struct{ user, system, idle, nice uint64 }
type ioCounter struct {
	id          string
	read, write uint64
	up          bool
	included    bool
}
type rawProcess struct {
	Process
	start, cpuTime uint64
}
type rawSample struct {
	cpu                               []cpuTicks
	cpuWrap32                         bool
	memory                            Memory
	gpu                               GPU
	disks, networks                   []ioCounter
	battery                           Battery
	uptime                            float64
	cpuError, diskError, networkError string
}
