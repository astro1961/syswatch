//go:build windows

package gpu

import (
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	modPdh                        = windows.NewLazySystemDLL("pdh.dll")
	procPdhOpenQueryW             = modPdh.NewProc("PdhOpenQueryW")
	procPdhAddEnglishCounterW     = modPdh.NewProc("PdhAddEnglishCounterW")
	procPdhCollectQueryData       = modPdh.NewProc("PdhCollectQueryData")
	procPdhGetFormattedCounterArr = modPdh.NewProc("PdhGetFormattedCounterArrayW")
	procPdhCloseQuery             = modPdh.NewProc("PdhCloseQuery")
)

const (
	pdhFmtDouble = 0x00000200
	pdhMoreData  = 0x800007D2
)

type pdhFmtCounterValueItemDouble struct {
	SzName   *uint16
	CStatus  uint32
	_pad     uint32
	ValFloat float64
}

type windowsCollector struct {
	nv          nvidiaProbe
	pdhReady    bool
	pdhFailed   bool
	query       uintptr
	utilCounter uintptr
	memCounter  uintptr
	adapterName string
	vramTotal   uint64
}

// NewCollector returns a Windows GPU collector (nvidia-smi -> Windows PDH GPU counters).
func NewCollector() Collector {
	name, vram := detectWindowsGPUAdapter()
	return &windowsCollector{
		adapterName: name,
		vramTotal:   vram,
	}
}

func (c *windowsCollector) Collect() Stats {
	if st, ok := c.nv.collect(); ok {
		return st
	}
	return c.collectPDH()
}

func (c *windowsCollector) Close() error {
	if c.pdhReady && c.query != 0 {
		procPdhCloseQuery.Call(c.query)
		c.query = 0
		c.pdhReady = false
	}
	return nil
}

func (c *windowsCollector) initPDH() bool {
	if c.pdhReady {
		return true
	}
	if c.pdhFailed {
		return false
	}
	r1, _, _ := procPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&c.query)))
	if r1 != 0 {
		c.pdhFailed = true
		return false
	}
	utilPath, _ := syscall.UTF16PtrFromString(`\GPU Engine(*)\Utilization Percentage`)
	r2, _, _ := procPdhAddEnglishCounterW.Call(c.query, uintptr(unsafe.Pointer(utilPath)), 0, uintptr(unsafe.Pointer(&c.utilCounter)))
	memPath, _ := syscall.UTF16PtrFromString(`\GPU Adapter Memory(*)\Dedicated Usage`)
	_, _, _ = procPdhAddEnglishCounterW.Call(c.query, uintptr(unsafe.Pointer(memPath)), 0, uintptr(unsafe.Pointer(&c.memCounter)))
	if r2 != 0 {
		procPdhCloseQuery.Call(c.query)
		c.pdhFailed = true
		return false
	}
	procPdhCollectQueryData.Call(c.query)
	c.pdhReady = true
	return true
}

func (c *windowsCollector) collectPDH() Stats {
	if !c.initPDH() {
		if c.adapterName != "" {
			return Stats{Available: true, Name: c.adapterName}
		}
		return Stats{Available: false, Name: "N/A"}
	}
	if r, _, _ := procPdhCollectQueryData.Call(c.query); r != 0 {
		return Stats{Available: false, Name: "N/A"}
	}
	utilSum := sumPDHCounterArray(c.utilCounter)
	vramUsed := uint64(sumPDHCounterArray(c.memCounter))

	name := c.adapterName
	if name == "" {
		name = "GPU"
	}
	st := Stats{
		Available: true,
		Name:      name,
		UtilPct:   clampFloat(utilSum, 0, 100),
		HasUtil:   true,
	}
	if c.vramTotal > 0 {
		st.VRAMUsed = vramUsed
		st.VRAMTotal = c.vramTotal
		st.HasVRAM = true
	}
	return st
}

func sumPDHCounterArray(counter uintptr) float64 {
	if counter == 0 {
		return 0
	}
	var bufSize, itemCount uint32
	r1, _, _ := procPdhGetFormattedCounterArr.Call(
		counter,
		pdhFmtDouble,
		uintptr(unsafe.Pointer(&bufSize)),
		uintptr(unsafe.Pointer(&itemCount)),
		0,
	)
	if r1 != pdhMoreData || bufSize == 0 {
		return 0
	}
	buf := make([]byte, bufSize)
	r2, _, _ := procPdhGetFormattedCounterArr.Call(
		counter,
		pdhFmtDouble,
		uintptr(unsafe.Pointer(&bufSize)),
		uintptr(unsafe.Pointer(&itemCount)),
		uintptr(unsafe.Pointer(&buf[0])),
	)
	if r2 != 0 || itemCount == 0 {
		return 0
	}
	itemSize := unsafe.Sizeof(pdhFmtCounterValueItemDouble{})
	var total float64
	for i := uint32(0); i < itemCount; i++ {
		ptr := (*pdhFmtCounterValueItemDouble)(unsafe.Pointer(&buf[uintptr(i)*itemSize]))
		if ptr.CStatus == 0 && ptr.ValFloat > 0 {
			total += ptr.ValFloat
		}
	}
	return total
}

func detectWindowsGPUAdapter() (string, uint64) {
	base := `SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}`
	for _, sub := range []string{"0000", "0001", "0002"} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, base+`\`+sub, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		name, _, err := k.GetStringValue("DriverDesc")
		var vram uint64
		if qw, _, err2 := k.GetIntegerValue("HardwareInformation.qwMemorySize"); err2 == nil {
			vram = qw
		}
		k.Close()
		if err == nil && strings.TrimSpace(name) != "" {
			return shortenGPUName(name), vram
		}
	}
	return "", 0
}
