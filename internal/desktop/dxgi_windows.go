package desktop

// Bildaufnahme über DXGI Desktop Duplication: Windows liefert die Bilder aus der Grafikausgabe, meldet ruhige
// Bilder selbst und kommt so auf deutlich höhere Bildraten als BitBlt. Geht das nicht (Remotedesktop, gedrehter
// Monitor, fehlender Treiber, Sicherheitsdesktop), bleibt es bei GDI (windows.go).

import (
	"errors"
	"fmt"
	"image"
	"syscall"
	"unsafe"
)

var (
	dxgiDLL  = syscall.NewLazyDLL("dxgi.dll")
	d3d11DLL = syscall.NewLazyDLL("d3d11.dll")

	procCreateDXGIFactory1 = dxgiDLL.NewProc("CreateDXGIFactory1")
	procD3D11CreateDevice  = d3d11DLL.NewProc("D3D11CreateDevice")

	iidIDXGIFactory1   = syscall.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	iidIDXGIOutput1    = syscall.GUID{Data1: 0x00cddea8, Data2: 0x939b, Data3: 0x4b83, Data4: [8]byte{0xa3, 0x40, 0xa6, 0x85, 0x22, 0x66, 0x66, 0xcc}}
	iidID3D11Texture2D = syscall.GUID{Data1: 0x6f15aaf2, Data2: 0xd208, Data3: 0x4e89, Data4: [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
)

// Stellen in den Methodentabellen (IUnknown belegt 0 bis 2).
const (
	mQueryInterface     = 0
	mRelease            = 2
	mFactoryEnumAdapt1  = 12
	mAdapterEnumOutputs = 7
	mOutputGetDesc      = 7
	mOutput1Duplicate   = 22
	mDeviceCreateTex2D  = 5
	mContextMap         = 14
	mContextUnmap       = 15
	mContextCopyRes     = 47
	mDuplAcquire        = 8
	mDuplRelease        = 14
	mTex2DGetDesc       = 10

	dxgiWaitTimeout = 0x887A0027
	smCMonitors     = 80
)

type dxObj struct{ vtbl *[64]uintptr }

// call ruft die Methode i auf. uintptrescapes hält Zeiger, die als uintptr übergeben werden, am Platz.
//
//go:uintptrescapes
func (o *dxObj) call(i int, args ...uintptr) uint32 {
	r, _, _ := syscall.SyscallN(o.vtbl[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return uint32(r)
}

func (o *dxObj) release() {
	if o != nil {
		o.call(mRelease)
	}
}

func hr(what string, r uint32) error {
	if int32(r) < 0 {
		return fmt.Errorf("%s: 0x%08X", what, r)
	}
	return nil
}

type outputDesc struct {
	DeviceName               [32]uint16
	Left, Top, Right, Bottom int32
	Attached                 int32
	Rotation                 uint32
	Monitor                  uintptr
}

type texDesc struct {
	Width, Height, MipLevels, ArraySize, Format, SampleCount, SampleQuality, Usage, BindFlags, CPUAccess, Misc uint32
}

type frameInfo struct {
	LastPresentTime, LastMouseUpdateTime int64
	AccumulatedFrames                    uint32
	RectsCoalesced, ProtectedMasked      int32
	PointerX, PointerY, PointerVisible   int32
	MetadataSize, PointerShapeSize       uint32
}

type mappedTex struct {
	Data                 *byte
	RowPitch, DepthPitch uint32
}

type dxgiOutput struct {
	device, context, dupl, staging *dxObj
	rect                           image.Rectangle // im virtuellen Desktop, Bildschirmkoordinaten
	have, asked                    bool            // have: DXGI hat mindestens ein echtes Bild geliefert
}

type dxgiCapture struct {
	outputs []*dxgiOutput
	last    *image.RGBA
	screen  image.Rectangle
}

func (c *dxgiCapture) close() {
	for _, o := range c.outputs {
		o.staging.release()
		o.dupl.release()
		o.context.release()
		o.device.release()
	}
	c.outputs, c.last = nil, nil
}

// newDXGI öffnet für jede Anzeige eine Duplizierung. screen ist der virtuelle Desktop.
func newDXGI(screen image.Rectangle) (c *dxgiCapture, err error) {
	for _, p := range []*syscall.LazyProc{procCreateDXGIFactory1, procD3D11CreateDevice} {
		if err := p.Find(); err != nil {
			return nil, err
		}
	}
	var factory *dxObj
	r, _, _ := procCreateDXGIFactory1.Call(uintptr(unsafe.Pointer(&iidIDXGIFactory1)), uintptr(unsafe.Pointer(&factory)))
	if err := hr("CreateDXGIFactory1", uint32(r)); err != nil {
		return nil, err
	}
	defer factory.release()
	c = &dxgiCapture{screen: screen}
	defer func() {
		if err != nil {
			c.close()
			c = nil
		}
	}()
	for a := 0; ; a++ {
		var adapter *dxObj
		if int32(factory.call(mFactoryEnumAdapt1, uintptr(a), uintptr(unsafe.Pointer(&adapter)))) < 0 {
			break
		}
		err = c.addAdapter(adapter)
		adapter.release()
		if err != nil {
			return c, err
		}
	}
	// Fehlt eine Anzeige (etwa an einem Adapter ohne Duplizierung), wäre das Bild unvollständig.
	if len(c.outputs) == 0 || len(c.outputs) != metric(smCMonitors) {
		return c, fmt.Errorf("%d von %d Anzeigen verfügbar", len(c.outputs), metric(smCMonitors))
	}
	return c, nil
}

func (c *dxgiCapture) addAdapter(adapter *dxObj) error {
	for i := 0; ; i++ {
		var output *dxObj
		if int32(adapter.call(mAdapterEnumOutputs, uintptr(i), uintptr(unsafe.Pointer(&output)))) < 0 {
			return nil
		}
		err := c.addOutput(adapter, output)
		output.release()
		if err != nil {
			return err
		}
	}
}

func (c *dxgiCapture) addOutput(adapter, output *dxObj) error {
	var desc outputDesc
	if err := hr("GetDesc", output.call(mOutputGetDesc, uintptr(unsafe.Pointer(&desc)))); err != nil {
		return err
	}
	if desc.Attached == 0 {
		return nil
	}
	if desc.Rotation > 1 {
		return errors.New("gedrehte Anzeige")
	}
	o := &dxgiOutput{rect: image.Rect(int(desc.Left), int(desc.Top), int(desc.Right), int(desc.Bottom))}
	c.outputs = append(c.outputs, o) // close() räumt auch halb eingerichtete auf
	r, _, _ := procD3D11CreateDevice.Call(uintptr(unsafe.Pointer(adapter)), 0 /* D3D_DRIVER_TYPE_UNKNOWN */, 0, 0, 0, 0,
		7 /* D3D11_SDK_VERSION */, uintptr(unsafe.Pointer(&o.device)), 0, uintptr(unsafe.Pointer(&o.context)))
	if err := hr("D3D11CreateDevice", uint32(r)); err != nil {
		return err
	}
	var output1 *dxObj
	if err := hr("IDXGIOutput1", output.call(mQueryInterface, uintptr(unsafe.Pointer(&iidIDXGIOutput1)), uintptr(unsafe.Pointer(&output1)))); err != nil {
		return err
	}
	defer output1.release()
	return hr("DuplicateOutput", output1.call(mOutput1Duplicate, uintptr(unsafe.Pointer(o.device)), uintptr(unsafe.Pointer(&o.dupl))))
}

// acquire holt das neueste Bild einer Anzeige in o.staging. changed: es gibt ein neues Bild.
func (o *dxgiOutput) acquire(timeout int) (changed bool, err error) {
	var info frameInfo
	var res *dxObj
	r := o.dupl.call(mDuplAcquire, uintptr(timeout), uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&res)))
	if r == dxgiWaitTimeout {
		return false, nil
	}
	if err := hr("AcquireNextFrame", r); err != nil {
		return false, err
	}
	defer o.dupl.call(mDuplRelease)
	defer res.release()
	if info.LastPresentTime == 0 { // nur der Mauszeiger hat sich bewegt
		return false, nil
	}
	var tex *dxObj
	if err := hr("ID3D11Texture2D", res.call(mQueryInterface, uintptr(unsafe.Pointer(&iidID3D11Texture2D)), uintptr(unsafe.Pointer(&tex)))); err != nil {
		return false, err
	}
	defer tex.release()
	var desc texDesc
	tex.call(mTex2DGetDesc, uintptr(unsafe.Pointer(&desc)))
	if int(desc.Width) != o.rect.Dx() || int(desc.Height) != o.rect.Dy() {
		return false, errors.New("Anzeigengröße geändert")
	}
	if o.staging == nil {
		desc.MipLevels, desc.ArraySize, desc.SampleCount, desc.SampleQuality = 1, 1, 1, 0
		desc.Usage, desc.BindFlags, desc.CPUAccess, desc.Misc = 3 /* STAGING */, 0, 0x20000 /* CPU_ACCESS_READ */, 0
		if err := hr("CreateTexture2D", o.device.call(mDeviceCreateTex2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&o.staging)))); err != nil {
			return false, err
		}
	}
	o.context.call(mContextCopyRes, uintptr(unsafe.Pointer(o.staging)), uintptr(unsafe.Pointer(tex)))
	o.have = true
	return true, nil
}

var errNoFrame = errors.New("noch kein Bild")

// capture liefert den ganzen Desktop. Ändert sich nichts, kommt dasselbe Bild noch einmal; ein geliefertes
// Bild wird nie nachträglich verändert.
//
// Windows liefert über DXGI erst etwas, wenn sich eine Anzeige ändert. Solange noch keine ein Bild gebracht hat,
// kommt errNoFrame; die Duplizierungen bleiben dabei offen. Sobald eine liefert, werden die noch ruhigen einmal
// aus seed (GDI) gefüllt: Was sich danach dort ändert, meldet DXGI.
func (c *dxgiCapture) capture(seed func() (*image.RGBA, error)) (*image.RGBA, error) {
	changed := make([]bool, len(c.outputs))
	any, ready := false, 0
	for i, o := range c.outputs {
		timeout := 0
		if !o.asked {
			o.asked, timeout = true, 100
		}
		ch, err := o.acquire(timeout)
		if err != nil {
			return nil, err
		}
		changed[i], any = ch, any || ch
		if o.have {
			ready++
		}
	}
	if ready == 0 {
		return nil, errNoFrame
	}
	if !any && c.last != nil {
		return c.last, nil
	}
	img := image.NewRGBA(image.Rect(0, 0, c.screen.Dx(), c.screen.Dy()))
	switch {
	case c.last != nil:
		copy(img.Pix, c.last.Pix)
	case ready < len(c.outputs):
		first, err := seed()
		if err != nil {
			return nil, err
		}
		if first.Rect != img.Rect {
			return nil, errors.New("Desktopgröße geändert")
		}
		copy(img.Pix, first.Pix)
	}
	for i, o := range c.outputs {
		if !o.have || (c.last != nil && !changed[i]) {
			continue
		}
		if err := o.copyTo(img, o.rect.Min.Sub(c.screen.Min)); err != nil {
			return nil, err
		}
	}
	c.last = img
	return img, nil
}

func (o *dxgiOutput) copyTo(img *image.RGBA, at image.Point) error {
	var m mappedTex
	if err := hr("Map", o.context.call(mContextMap, uintptr(unsafe.Pointer(o.staging)), 0, 1 /* D3D11_MAP_READ */, 0, uintptr(unsafe.Pointer(&m)))); err != nil {
		return err
	}
	defer o.context.call(mContextUnmap, uintptr(unsafe.Pointer(o.staging)), 0)
	w, h, pitch := o.rect.Dx(), o.rect.Dy(), int(m.RowPitch)
	if !(image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}).In(img.Rect) || pitch < w*4 {
		return errors.New("Anzeige außerhalb des Desktops")
	}
	src := unsafe.Slice(m.Data, pitch*(h-1)+w*4)
	Rows(h, func(from, to int) {
		for y := from; y < to; y++ {
			bgraToRGBA(img.Pix[img.PixOffset(at.X, at.Y+y):][:w*4], src[y*pitch:][:w*4])
		}
	})
	return nil
}
