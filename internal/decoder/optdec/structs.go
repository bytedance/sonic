package optdec

import (
	"reflect"
	"unsafe"

	"github.com/bytedance/sonic/internal/decoder/consts"
	caching "github.com/bytedance/sonic/internal/optcaching"
	"github.com/bytedance/sonic/internal/resolver"
)

type fieldEntry struct {
	resolver.FieldMeta
	fieldDec decFunc
}

type fieldSlot struct {
	dec    decFunc
	offset uintptr
}

type structDecoder struct {
	fieldMap   *caching.FieldCache
	slots      []fieldSlot
	structName string
	typ        reflect.Type
}

func (d *structDecoder) FromDom(vp unsafe.Pointer, node Node, ctx *context) error {
	if node.IsNull() {
		return nil
	}

	var gerr error
	obj, ok := node.AsObj()
	if !ok {
		return error_mismatch(node, ctx, d.typ)
	}

	slots := d.slots

	next := obj.Children()
	size := obj.Len()
	caseSensitive := ctx.Options()&uint64(consts.OptionCaseSensitive) != 0
	for i, n := 0, size; i < n; i++ {
		key, _ := NewNode(next).AsStrRef(ctx)
		val := NewNode(PtrOffset(next, 1))
		next = val.Next()

		// find field idx
		idx := d.fieldMap.Get(key, caseSensitive)
		if idx == -1 {
			if Options(ctx.Options())&OptionDisableUnknown != 0 {
				return error_field(key)
			}
			continue
		}

		slot := &slots[idx]
		elem := unsafe.Pointer(uintptr(vp) + slot.offset)
		err := slot.dec.FromDom(elem, val, ctx)

		// deal with mismatch type errors
		if gerr == nil && err != nil {
			// TODO: better error info
			gerr = err
		}
	}
	return gerr
}
