package targeting

import "testing"

func TestRolloutBucketContract(t *testing.T) {
	for _, tc := range []struct {
		environment, flag, subject string
		bucket                     uint64
	}{
		{"production", "target", "alice", 98},
		{"production", "target", "bob", 27},
		{"production", "target", "Zoë", 94},
		{"staging", "target", "alice", 74},
		{"production", "target-2", "alice", 80},
		{"ab", "c", "d", 15},
		{"a", "bc", "d", 72},
	} {
		if bucket := rolloutBucket(tc.environment, tc.flag, tc.subject); bucket != tc.bucket {
			t.Errorf("bucket(%q, %q, %q) = %d, want %d", tc.environment, tc.flag, tc.subject, bucket, tc.bucket)
		}
		for percent := 0; percent <= 100; percent++ {
			r, err := NewRollout(percent)
			if err != nil {
				t.Fatal(err)
			}
			want := int(tc.bucket) < percent
			if got := r.Evaluate(tc.environment, tc.flag, tc.subject, !want); got != want {
				t.Fatalf("%q at %d%% = %t, want %t", tc.subject, percent, got, want)
			}
		}
	}
}

func TestRolloutDefaults(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		if (Rollout{}).Evaluate("env", "flag", "alice", enabled) != enabled {
			t.Fatal("unset rollout overrode default")
		}
		for _, percent := range []int{0, 42, 100} {
			r, err := NewRollout(percent)
			if err != nil {
				t.Fatal(err)
			}
			if r.Evaluate("env", "flag", "", enabled) != enabled {
				t.Fatalf("%d%% overrode default for missing subject", percent)
			}
		}
	}
}
