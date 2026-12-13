package registry

import (
	"errors"
	"reflect"
	"testing"
)

func TestRegistryDispatch(t *testing.T) {
	reg := NewRegistry(Tool{
		Name: "echo",
		Handler: func(args map[string]any) (map[string]any, error) {
			return map[string]any{"echoed": args["text"]}, nil
		},
	})

	resp, err := reg.Dispatch("echo", map[string]any{"text": "ping"})
	if err != nil {
		t.Fatalf("Dispatch(echo): %v", err)
	}
	if resp["echoed"] != "ping" {
		t.Errorf("resp = %v, want echoed=ping", resp)
	}
}

func TestRegistryDispatchUnknownTool(t *testing.T) {
	reg := NewRegistry()
	if _, err := reg.Dispatch("nope", nil); err == nil {
		t.Fatal("Dispatch(nope) err = nil, want error")
	}

	var nilReg *Registry
	if _, err := nilReg.Dispatch("nope", nil); err == nil {
		t.Fatal("nil Registry Dispatch err = nil, want error")
	}
}

func TestRegistryDispatchHandlerError(t *testing.T) {
	wantErr := errors.New("boom")
	reg := NewRegistry(Tool{
		Name: "fail",
		Handler: func(args map[string]any) (map[string]any, error) {
			return nil, wantErr
		},
	})

	if _, err := reg.Dispatch("fail", nil); !errors.Is(err, wantErr) {
		t.Errorf("Dispatch(fail) err = %v, want %v", err, wantErr)
	}
}

func TestRegistrySkipsInvalidAndReplaces(t *testing.T) {
	reg := NewRegistry(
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

	if got, want := reg.Names(), []string{"a", "b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Names() = %v, want %v", got, want)
	}

	resp, err := reg.Dispatch("a", nil)
	if err != nil {
		t.Fatalf("Dispatch(a): %v", err)
	}
	if resp["v"] != 3 {
		t.Errorf("Dispatch(a) resp = %v, want later registration v=3", resp)
	}
}

func TestRegistryNamesNil(t *testing.T) {
	var reg *Registry
	if names := reg.Names(); names != nil {
		t.Errorf("nil Registry Names() = %v, want nil", names)
	}
}
