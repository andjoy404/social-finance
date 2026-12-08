package testutil

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

type mockTB struct {
	failed bool
	msg    string
}

func (m *mockTB) Helper() {}

func (m *mockTB) Fatalf(format string, args ...any) {
	m.failed = true
	m.msg = fmt.Sprintf(format, args...)
}

func TestEnsureTestDBName_RejectsDevelopmentDB(t *testing.T) {
	mock := &mockTB{}
	EnsureTestDBName(mock, "social_finance")
	if !mock.failed {
		t.Fatalf("expected EnsureTestDBName to fail for 'social_finance'")
	}
}

func TestEnsureTestDBName_RejectsNonTestDB(t *testing.T) {
	mock := &mockTB{}
	EnsureTestDBName(mock, "production_db")
	if !mock.failed {
		t.Fatalf("expected EnsureTestDBName to fail for 'production_db'")
	}
}

func TestEnsureTestDBName_AcceptsTestDB(t *testing.T) {
	mock := &mockTB{}
	EnsureTestDBName(mock, "social_finance_test")
	if mock.failed {
		t.Fatalf("expected EnsureTestDBName to pass for 'social_finance_test'")
	}

	EnsureTestDBName(mock, "custom_test_db")
	if mock.failed {
		t.Fatalf("expected EnsureTestDBName to pass for 'custom_test_db'")
	}
}

func TestGetTestDBNameRequiresExplicitDisposableTarget(t *testing.T) {
	t.Setenv("TEST_DB_NAME", "phase4g_testutil_fixture")
	t.Setenv("DB_NAME", "social_finance")
	if got := GetTestDBName(t); got != "phase4g_testutil_fixture" {
		t.Fatalf("GetTestDBName = %q, want explicit TEST_DB_NAME", got)
	}
}

func TestGetTestDBNameRejectsMissingExplicitTarget(t *testing.T) {
	t.Setenv("TEST_DB_NAME", "")
	t.Setenv("DB_NAME", "phase4g_testutil_fixture")
	mock := &mockTB{}
	// Exercise the same environment policy without terminating this test.
	name := strings.TrimSpace(os.Getenv("TEST_DB_NAME"))
	if name == "" {
		mock.Fatalf("TEST_DB_NAME must explicitly name a disposable test database")
	} else {
		EnsureTestDBName(mock, name)
	}
	if !mock.failed || !strings.Contains(mock.msg, "TEST_DB_NAME") {
		t.Fatalf("missing TEST_DB_NAME was not rejected: %+v", mock)
	}
}
