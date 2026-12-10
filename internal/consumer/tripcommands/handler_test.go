package tripcommands

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
)

func TestValidDuplicateAndInvalidCommand(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		t.Run(map[bool]string{false: "new", true: "duplicate"}[duplicate], func(t *testing.T) {
			ctrl := gomock.NewController(t)
			creator := NewMockcommandCreator(ctrl)
			id, driver := uuid.New(), uuid.New()
			payload, err := json.Marshal(map[string]any{"command_id": id, "user_id": uuid.New(), "driver_id": driver, "start_point": map[string]any{"latitude": 0, "longitude": 0}, "end_point": map[string]any{"latitude": 1, "longitude": 1}, "price": 0, "issued_at": time.Now().UTC(), "future_field": "ignored"})
			if err != nil {
				t.Fatal(err)
			}
			creator.EXPECT().Execute(t.Context(), id, gomock.Any()).Return(duplicate, nil)
			result, err := New(creator).Execute(t.Context(), payload, []byte(driver.String()))
			want := "ok"
			if duplicate {
				want = "duplicate"
			}
			if err != nil || result != want {
				t.Fatalf("result %s, error %v", result, err)
			}
		})
	}
	t.Run("invalid", func(t *testing.T) {
		creator := NewMockcommandCreator(gomock.NewController(t))
		result, err := New(creator).Execute(t.Context(), []byte("{"), nil)
		if err == nil || result != "invalid_json" {
			t.Fatalf("result %s, error %v", result, err)
		}
	})
}

func TestCommandAcceptsMatchingUUIDKey(t *testing.T) {
	creator := NewMockcommandCreator(gomock.NewController(t))
	id, driver := uuid.New(), uuid.New()
	key := strings.ToUpper(driver.String())
	payload := []byte(fmt.Sprintf(`{"command_id":%q,"user_id":%q,"driver_id":%q,"start_point":{"latitude":0,"longitude":0},"end_point":{"latitude":1,"longitude":1},"price":0,"issued_at":"2026-01-01T00:00:00Z"}`, id.String(), uuid.NewString(), key))
	creator.EXPECT().Execute(gomock.Any(), id, gomock.Any()).Return(false, nil)
	if result, err := New(creator).Execute(t.Context(), payload, []byte(key)); err != nil || result != "ok" {
		t.Fatalf("result %s, error %v", result, err)
	}
}
