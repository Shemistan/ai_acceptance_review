package browser

import (
	"context"
	"errors"
	"fmt"
	"math"
)

var (
	ErrSelector   = errors.New("selector_drift: expected a unique element")
	ErrObstructed = errors.New("element is outside the viewport or obstructed")
)

type Element struct {
	Environment   Environment `json:"environment"`
	BackendNodeID int         `json:"backend_node_id"`
	Role          string      `json:"role,omitempty"`
	Name          string      `json:"name,omitempty"`
	session       *Session
	world         int
}

func (s *Session) element(id int) (Element, error) {
	if id <= 0 || s.world == 0 {
		return Element{}, ErrSelector
	}
	return Element{Environment: s.env, BackendNodeID: id, session: s, world: s.world}, nil
}

func (s *Session) ByRole(ctx context.Context, role, name string) (Element, error) {
	type value struct{ Value string }
	var tree struct {
		Nodes []struct {
			Ignored          bool
			Role, Name       value
			BackendDOMNodeID int
		}
	}
	if role == "" {
		return Element{}, ErrSelector
	}
	if err := s.call(ctx, "Accessibility.getFullAXTree", nil, &tree); err != nil {
		return Element{}, err
	}
	id := 0
	for _, node := range tree.Nodes {
		if !node.Ignored && node.Role.Value == role && node.Name.Value == name {
			if id != 0 || node.BackendDOMNodeID == 0 {
				return Element{}, ErrSelector
			}
			id = node.BackendDOMNodeID
		}
	}
	el, err := s.element(id)
	if err == nil {
		el.Role, el.Name = role, name
	}
	return el, err
}

// ByCSS takes a fixed selector from the approved operation registry.
func (s *Session) ByCSS(ctx context.Context, selector string) (Element, error) {
	var doc struct{ Root struct{ NodeID int } }
	if err := s.call(ctx, "DOM.getDocument", params{"depth": 0}, &doc); err != nil {
		return Element{}, err
	}
	var matches struct{ NodeIDs []int }
	if err := s.call(ctx, "DOM.querySelectorAll", params{"nodeId": doc.Root.NodeID, "selector": selector}, &matches); err != nil {
		return Element{}, err
	}
	if len(matches.NodeIDs) != 1 {
		return Element{}, ErrSelector
	}
	var desc struct{ Node struct{ BackendNodeID int } }
	if err := s.call(ctx, "DOM.describeNode", params{"nodeId": matches.NodeIDs[0]}, &desc); err != nil {
		return Element{}, err
	}
	return s.element(desc.Node.BackendNodeID)
}

type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type Geometry struct {
	Environment  Environment `json:"environment"`
	Bounds       Rect        `json:"bounds"`
	TextClipped  bool        `json:"text_clipped"`
	TextOverflow string      `json:"text_overflow"`
	ClientWidth  int         `json:"client_width"`
	ScrollWidth  int         `json:"scroll_width"`
	Clipped      bool        `json:"clipped"`
	Disabled     bool        `json:"disabled"`
}

// CSS text-overflow:ellipsis alone does not imply that any text was lost.
const measureElement = `function() {
 const r=this.getBoundingClientRect(), style=getComputedStyle(this);
 let clipped=r.left<0 || r.top<0 || r.right>innerWidth || r.bottom>innerHeight;
 for(let p=this.parentElement; p; p=p.parentElement) {
   const b=p.getBoundingClientRect(), s=getComputedStyle(p);
   const left=b.left+p.clientLeft, top=b.top+p.clientTop;
   if(s.overflowX!=="visible" && (r.left<left || r.right>left+p.clientWidth)) clipped=true;
   if(s.overflowY!=="visible" && (r.top<top || r.bottom>top+p.clientHeight)) clipped=true;
 }
 return {client_width:this.clientWidth,scroll_width:this.scrollWidth,
   text_overflow:style.textOverflow,clipped,disabled:this.matches(":disabled") || this.getAttribute("aria-disabled")==="true"};
}`

func (s *Session) resolve(ctx context.Context, id int) (string, error) {
	var reply struct{ Object struct{ ObjectID string } }
	if err := s.call(ctx, "DOM.resolveNode", params{"backendNodeId": id, "executionContextId": s.world, "objectGroup": "taskcheck"}, &reply); err != nil {
		return "", err
	}
	if reply.Object.ObjectID == "" {
		return "", ErrSelector
	}
	return reply.Object.ObjectID, nil
}

type runtimeResult[T any] struct {
	Result           struct{ Value *T }
	ExceptionDetails *struct{}
}

func (s *Session) Measure(ctx context.Context, el Element) (Geometry, error) {
	if el.session != s || el.world != s.world {
		return Geometry{}, ErrSelector
	}
	var reply struct{ Model struct{ Border []float64 } }
	if err := s.call(ctx, "DOM.getBoxModel", params{"backendNodeId": el.BackendNodeID}, &reply); err != nil {
		return Geometry{}, err
	}
	q := reply.Model.Border
	if len(q) != 8 {
		return Geometry{}, errors.New("invalid box model")
	}
	left, right, top, bottom := q[0], q[0], q[1], q[1]
	for i := 2; i < 8; i += 2 {
		left, right = min(left, q[i]), max(right, q[i])
		top, bottom = min(top, q[i+1]), max(bottom, q[i+1])
	}
	obj, err := s.resolve(ctx, el.BackendNodeID)
	if err != nil {
		return Geometry{}, err
	}
	var result runtimeResult[Geometry]
	if err := s.call(ctx, "Runtime.callFunctionOn", params{"objectId": obj, "functionDeclaration": measureElement, "returnByValue": true}, &result); err != nil {
		return Geometry{}, err
	}
	if result.ExceptionDetails != nil || result.Result.Value == nil {
		return Geometry{}, errors.New("geometry unavailable")
	}
	g := *result.Result.Value
	g.Environment = s.env
	g.Bounds = Rect{left, top, right - left, bottom - top}
	g.TextClipped = g.ScrollWidth > g.ClientWidth
	return g, nil
}

const containsHit = `function(hit) { return this.contains(hit) }`

func (s *Session) Click(ctx context.Context, el Element) error {
	g, err := s.Measure(ctx, el)
	if err != nil {
		return err
	}
	b := g.Bounds
	x, y := int(math.Floor(b.X+b.Width/2)), int(math.Floor(b.Y+b.Height/2))
	if g.Disabled || b.Width <= 0 || b.Height <= 0 || x < 0 || y < 0 || x >= s.env.Viewport.Width || y >= s.env.Viewport.Height {
		return ErrObstructed
	}
	var hit struct{ BackendNodeID int }
	if err := s.call(ctx, "DOM.getNodeForLocation", params{"x": x, "y": y}, &hit); err != nil {
		return err
	}
	if hit.BackendNodeID == 0 {
		return ErrObstructed
	}
	if hit.BackendNodeID != el.BackendNodeID {
		// Labels and icons inside the button are legitimate hit targets.
		button, err := s.resolve(ctx, el.BackendNodeID)
		if err != nil {
			return err
		}
		child, err := s.resolve(ctx, hit.BackendNodeID)
		if err != nil {
			return err
		}
		var check runtimeResult[bool]
		if err := s.call(ctx, "Runtime.callFunctionOn", params{"objectId": button, "functionDeclaration": containsHit, "arguments": []params{{"objectId": child}}, "returnByValue": true}, &check); err != nil {
			return err
		}
		if check.ExceptionDetails != nil || check.Result.Value == nil || !*check.Result.Value {
			return ErrObstructed
		}
	}
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		if err := s.call(ctx, "Input.dispatchMouseEvent", params{"type": kind, "x": x, "y": y, "button": "left", "clickCount": 1}, nil); err != nil {
			return err
		}
	}
	return nil
}

func (s *Session) InsertText(ctx context.Context, el Element, text string) error {
	if el.session != s || el.world != s.world {
		return ErrSelector
	}
	if err := s.call(ctx, "DOM.focus", params{"backendNodeId": el.BackendNodeID}, nil); err != nil {
		return fmt.Errorf("focus: %w", err)
	}
	return s.call(ctx, "Input.insertText", params{"text": text}, nil)
}
