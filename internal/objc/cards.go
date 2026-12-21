// cards.go holds the view class of a card window. Its mouse methods are one
// assembly stub, because AppKit calls them as plain C.

package objc

import (
	"encoding/binary"
	"io"
	"log/slog"
	"math"
	"os"
	"sync"
)

var (
	stubSelLocation uintptr
	stubCardFD      uintptr
)

// The kinds of a CardEvent.
const (
	CardDown = iota
	CardUp
	CardMove
	CardLeave
)

// CardEvent is one thing the mouse did on a card view. X and Y are in the
// points of the window, from its bottom left corner.
type CardEvent struct {
	Kind int
	View ID
	X, Y float64
}

// cardSelectors gives the kind of event for each mouse method of the view.
// Ctrl with a click is the secondary click on a Mac. A card opens under
// Ctrl. The right button counts as the left one.
var cardSelectors = map[string]int{
	"mouseDown:":         CardDown,
	"rightMouseDown:":    CardDown,
	"mouseUp:":           CardUp,
	"rightMouseUp:":      CardUp,
	"mouseMoved:":        CardMove,
	"mouseDragged:":      CardMove,
	"rightMouseDragged:": CardMove,
	"mouseEntered:":      CardMove,
	"mouseExited:":       CardLeave,
}

var (
	cardOnce   sync.Once
	cardClass  ID
	cardErr    error
	cardEvents = make(chan CardEvent, 1024)
	// cardPipe keeps the write end open for the life of the process.
	cardPipe *os.File
)

// ModifierControl is the bit of the Ctrl key in the modifier flags of AppKit.
const ModifierControl = 1 << 18

// CardViewClass returns an NSImageView subclass that reports the mouse. Each
// event of each view of the class arrives on the channel.
func CardViewClass() (ID, <-chan CardEvent, error) {
	cardOnce.Do(func() { cardErr = makeCardView() })
	return cardClass, cardEvents, cardErr
}

func makeCardView() error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	cardPipe = w
	stubCardFD = w.Fd()
	stubMsgSend = fn.msgSend
	stubWrite = fn.write
	stubSelLocation = Sel("locationInWindow")
	mouse, yes := cardStubAddrs()
	// A click on a window of an application that is not active must reach the view.
	methods := []method{{"acceptsFirstMouse:", "B@:@", yes}}
	kinds := map[uintptr]int{}
	for sel, kind := range cardSelectors {
		methods = append(methods, method{sel, "v@:@", mouse})
		kinds[Sel(sel)] = kind
	}
	if cardClass, err = subclass("NSImageView", "BeaconCardView", methods); err != nil {
		return err
	}
	go func() {
		var buf [32]byte
		for {
			if _, err := io.ReadFull(r, buf[:]); err != nil {
				return
			}
			word := func(i int) uint64 { return binary.LittleEndian.Uint64(buf[8*i:]) }
			ev := CardEvent{
				Kind: kinds[uintptr(word(0))],
				View: uintptr(word(1)),
				X:    math.Float64frombits(word(2)),
				Y:    math.Float64frombits(word(3)),
			}
			// The main thread writes the pipe. This reader must not wait on a slow consumer.
			select {
			case cardEvents <- ev:
			default:
				slog.Error("a mouse event on a card was dropped: nothing reads the card events")
			}
		}
	}()
	return nil
}
