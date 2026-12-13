package reg

import (
	"errors"
	"reflect"
	"testing"
)

func TestDispatch(t *testing.T) {
	r := New(Tool{
		Name: "echo",
		Handler: func(args map[string]any) (map[string]any, error) {
			return map[string]any{"echoed": args["text"]}, nil
		},
	})

	resp, err := r.Dispatch("echo", map[string]any{"text": "ping"})
	if err != nil {
		t.Fatalf("Dispatch(echo): %v", err)
	}
	if resp["echoed"] != "ping" {
		t.Errorf("resp = %v, want echoed=ping", resp)
	}
}

func TestDispatchUnknownTool(t *testing.T) {
	r := New()
	if _, err := r.Dispatch("nope", nil); err == nil {
		t.Fatal("Dispatch(nope) err = nil, want error")
	}

	var nilReg *Reg
	if _, err := nilReg.Dispatch("nope", nil); err == nil {
		t.Fatal("nil Reg Dispatch err = nil, want error")
	}
}

func TestDispatchHandlerError(t *testing.T) {
	wantErr := errors.New("boom")
	r := New(Tool{
		Name: "fail",
		Handler: func(args map[string]any) (map[string]any, error) {
			return nil, wantErr
		},
	})

	if _, err := r.Dispatch("fail", nil); !errors.Is(err, wantErr) {
		t.Errorf("Dispatch(fail) err = %v, want %v", err, wantErr)
	}
}

func TestSkipsInvalidAndReplaces(t *testing.T) {
	r := New(
		Tool{Name: "", Handler: func(args map[string]any) (map[string]any, error) { return nil, nil }},
		Tool{Name: "nilhandler"},
		Tool{Name: "a", Handler: func(args map[string]any) (map[string]any, error) {
			return map[string]any{"v": 1}, nil
		}},
		Tool{Name: "b", Handler: func(args map[string]any) (map[string]any, error) {
			return map[string]any{"v": 2}, nil
		}},
		Tool{Name: "a", Handler: func(args map[string]any) (map[string]any, error) {
			return map[string]any{"v": 3}, nil
		}},
	)

	if got, want := r.Names(), []string{"a", "b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Names() = %v, want %v", got, want)
	}

	resp, err := r.Dispatch("a", nil)
	if err != nil {
		t.Fatalf("Dispatch(a): %v", err)
	}
	if resp["v"] != 3 {
		t.Errorf("Dispatch(a) resp = %v, want later registration v=3", resp)
	}
}

func TestNamesNil(t *testing.T) {
	var r *Reg
	if names := r.Names(); names != nil {
		t.Errorf("nil Reg Names() = %v, want nil", names)
	}
}
