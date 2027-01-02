package screenshot

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -L/usr/lib/swift -framework Cocoa -framework ScreenCaptureKit -framework Vision -framework CoreImage -framework ImageIO -framework CoreGraphics -framework QuartzCore
#include <stdlib.h>
#include "native.h"
*/
import "C"

import (
	"encoding/json"
	"log"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
	"rockshinops/internal/localization"
)

type darwinAdapter struct{}

var current atomic.Pointer[Engine]

func platform(e *Engine) adapter {
	current.Store(e)
	return darwinAdapter{}
}

func publish(from, to string) error { return unix.RenamexNp(from, to, unix.RENAME_EXCL) }

func (darwinAdapter) permission(request, declined bool) bool {
	return bool(C.shotPermission(C.bool(request), C.bool(declined)))
}
func (darwinAdapter) dismiss(id uint64) { C.shotDismiss(C.uint64_t(id)) }
func (darwinAdapter) closePins()        { C.shotClosePins() }
func (darwinAdapter) localizePins() {
	data, _ := json.Marshal(captureLabels())
	payload := C.CString(string(data))
	defer C.free(unsafe.Pointer(payload))
	C.shotLocalizePins(payload)
}
func (darwinAdapter) notice(msg string) {
	text := C.CString(msg)
	defer C.free(unsafe.Pointer(text))
	C.shotNotice(text)
}
func captureLabels() map[string]string {
	labels := map[string]string{}
	for _, k := range []string{
		"直线", "翻译截图", "选择翻译语言", "识别二维码",
		"滚动截图", "未检测到二维码", "无法识别二维码", "翻译结果",
		"正在翻译…", "翻译失败，请检查系统翻译语言包", "自动选择目标语言", "简体中文",
		"繁体中文", "英语", "日语", "韩语",
		"法语", "德语", "西班牙语", "请在标注前滚动截图",
		"向下缓慢滚动", "未找到重叠内容，请向上滚动一些", "已达长图上限", "选区过小或过大，请重新框选",
		"正在获取画面…", "滚动截图失败，请重试",
		"标签", "荧光笔", "水印", "字号", "不透明度", "细线",
		"中线", "粗线", "自由涂抹", "框选涂抹", "红色", "黄色",
		"绿色", "蓝色", "黑色", "灰色", "白色", "完成并复制",
		"拖动工具栏，单击查看更多工具", "截图", "提取文字", "框选区域以提取文字", "输入水印文字",
		"坐标", "按 ⌘ + C 复制色值", "按 Shift 切换 RGB/HEX", "无法读取色值",
		"选择区域", "矩形", "椭圆", "箭头", "画笔", "马赛克", "模糊", "文字", "序号",
		"撤销", "重做", "识别文字", "贴图", "保存", "复制", "取消", "关闭", "复制文字", "返回标注",
		"截图失败，请重试", "请在设置中允许屏幕录制后再截图", "显示器发生变化，请重新截图",
		"已达到贴图数量或内存上限", "无法识别文字", "未识别到文字", "不支持所选识别语言",
		"无法写入剪贴板", "截图已保存", "拖动选择区域，或单击选择窗口", "正在识别文字…", "正在处理…",
	} {
		labels[k] = localization.T(k)
	}
	return labels
}

func (darwinAdapter) capture(id uint64, launcher uintptr, cfg Config) {
	data, _ := json.Marshal(map[string]any{
		"labels": captureLabels(), "languages": cfg.OCRLanguages,
		"maxScrollPixels": cfg.MaxScrollPixels, "scrollIntervalMs": cfg.ScrollIntervalMs,
	})
	payload := C.CString(string(data))
	defer C.free(unsafe.Pointer(payload))
	C.shotStart(C.uint64_t(id), C.uintptr_t(launcher), payload)
}

//export goShotReady
func goShotReady(id C.uint64_t) C.bool { return C.bool(current.Load().ready(uint64(id))) }

//export goShotDenied
func goShotDenied(id C.uint64_t) { current.Load().denied(uint64(id)) }

//export goShotCanStart
func goShotCanStart(id C.uint64_t) C.bool { return C.bool(current.Load().canStartOutput(uint64(id))) }

//export goShotEnd
func goShotEnd(id C.uint64_t) { current.Load().end(uint64(id)) }

//export goShotReserve
func goShotReserve(id C.uint64_t, stride, height C.int64_t) C.uint64_t {
	return C.uint64_t(current.Load().reserve(uint64(id), int64(stride), int64(height)))
}

//export goShotCommitPin
func goShotCommitPin(id C.uint64_t) C.bool { return C.bool(current.Load().commitPin(uint64(id))) }

//export goShotClose
func goShotClose(id C.uint64_t, release C.bool) { current.Load().closePin(uint64(id), bool(release)) }

//export goShotSave
func goShotSave(id C.uint64_t, image unsafe.Pointer) *C.char {
	o := &current.Load().out
	dir, format, ok := o.target(uint64(id))
	if !ok {
		return C.CString("")
	}
	at := time.Now()
	var size C.size_t
	buf := C.shotEncode(image, C.bool(format == "jpg"), &size)
	if buf == nil {
		return C.CString(localization.T("无法保存截图"))
	}
	defer C.free(buf)
	if err := o.save(uint64(id), dir, format, unsafe.Slice((*byte)(buf), int(size)), at); err != nil {
		if err == errCanceled {
			return C.CString("")
		}
		log.Printf("save screenshot: %v", err)
		return C.CString(localization.T("无法保存截图") + ": " + err.Error())
	}
	return nil
}
