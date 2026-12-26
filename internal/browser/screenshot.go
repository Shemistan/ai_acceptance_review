package browser

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"math"
	"time"
)

func (s *Session) createWorld(ctx context.Context, frame string) error {
	var reply struct{ ExecutionContextID int }
	if err := s.call(ctx, "Page.createIsolatedWorld", params{"frameId": frame, "worldName": "taskcheck"}, &reply); err != nil {
		return err
	}
	if reply.ExecutionContextID <= 0 {
		return errors.New("missing isolated world")
	}
	s.world = reply.ExecutionContextID
	return nil
}

const prepareFrame = `(async () => {
 if (!globalThis.taskcheckStyles) {
   const sheet = new CSSStyleSheet();
   sheet.replaceSync("*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important}");
   document.adoptedStyleSheets=[...document.adoptedStyleSheets,sheet];
   globalThis.taskcheckStyles=sheet;
 }
 await new Promise(resolve=>requestAnimationFrame(resolve));
 await Promise.all(Array.from(document.images, img=>img.decode()));
 await document.fonts.ready;
 await new Promise(resolve=>requestAnimationFrame(resolve));
 return true;
})()`

type Screenshot struct {
	Environment Environment `json:"environment"`
	Clip        Rect        `json:"clip"`
	PNG         []byte      `json:"-"`
}

var ErrUnstable = errors.New("unstable: no two consecutive equal frames")

// Capture uses CSS pixels at the current scroll position. An empty clip
// selects the viewport. It does not scroll the target into view.
func (s *Session) Capture(ctx context.Context, clip Rect) (Screenshot, error) {
	if s.world == 0 {
		return Screenshot{}, errors.New("no loaded document")
	}
	v := s.env.Viewport
	if clip == (Rect{}) {
		clip = Rect{0, 0, float64(v.Width), float64(v.Height)}
	}
	if !(clip.X >= 0 && clip.Y >= 0 && clip.Width > 0 && clip.Height > 0 && clip.X+clip.Width <= float64(v.Width) && clip.Y+clip.Height <= float64(v.Height)) {
		return Screenshot{}, errors.New("clip outside viewport")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var ready runtimeResult[bool]
	if err := s.call(ctx, "Runtime.evaluate", params{"contextId": s.world, "expression": prepareFrame, "awaitPromise": true, "returnByValue": true}, &ready); err != nil {
		return Screenshot{}, err
	}
	if ready.ExceptionDetails != nil || ready.Result.Value == nil || !*ready.Result.Value {
		return Screenshot{}, errors.New("fonts or images not ready")
	}
	args := params{"format": "png", "fromSurface": true, "captureBeyondViewport": false,
		"clip": params{"x": clip.X, "y": clip.Y, "width": clip.Width, "height": clip.Height, "scale": 1 / s.env.DPR}}
	var last []byte
	for attempt := 0; attempt < 10; attempt++ {
		var frame struct{ Data []byte }
		if err := s.call(ctx, "Page.captureScreenshot", args, &frame); err != nil {
			return Screenshot{}, err
		}
		config, err := png.DecodeConfig(bytes.NewReader(frame.Data))
		if err != nil {
			return Screenshot{}, err
		}
		if math.Abs(float64(config.Width)-clip.Width) >= 1 || math.Abs(float64(config.Height)-clip.Height) >= 1 {
			return Screenshot{}, errors.New("screenshot dimensions differ from CSS clip")
		}
		if bytes.Equal(last, frame.Data) {
			return Screenshot{Environment: s.env, Clip: clip, PNG: frame.Data}, nil
		}
		last = frame.Data
	}
	return Screenshot{}, ErrUnstable
}
