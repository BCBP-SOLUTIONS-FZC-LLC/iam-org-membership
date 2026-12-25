package metrics

import (
	"errors"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
)

func TestCovEventLabel_Oversized(t *testing.T) {
	assert.Equal(t, "__oversized__", eventLabel(strings.Repeat("x", 129)))
	assert.Equal(t, "unknown", eventLabel(""))
}

func TestCovMustShared(t *testing.T) {
	existing := prometheus.NewCounter(prometheus.CounterOpts{Name: "cov_existing_total"})
	fresh := prometheus.NewCounter(prometheus.CounterOpts{Name: "cov_fresh_total"})
	got := mustShared[prometheus.Counter](fresh, prometheus.AlreadyRegisteredError{ExistingCollector: existing, NewCollector: fresh})
	assert.Same(t, existing, got, "an already registered collector is reused")
	assert.Panics(t, func() { mustShared[prometheus.Counter](fresh, errors.New("boom")) })
	assert.Panics(t, func() { must(1, errors.New("boom")) })
}

func TestCovRoleMemberAndDepartmentListCounters(t *testing.T) {
	oldR, oldD, oldV := RoleMemberList, DepartmentList, RLSViolations
	t.Cleanup(func() { RoleMemberList, DepartmentList, RLSViolations = oldR, oldD, oldV })
	RoleMemberList = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "cov_role_total"}, []string{"result"})
	DepartmentList = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "cov_dept_total"}, []string{"result"})
	IncRoleMemberList("success")
	IncDepartmentList("error")
	assert.Equal(t, 1.0, testutil.ToFloat64(RoleMemberList.WithLabelValues("success")))
	assert.Equal(t, 1.0, testutil.ToFloat64(DepartmentList.WithLabelValues("error")))
	RLSViolations = nil
	assert.NotPanics(t, func() { AddRLSViolations("other", 1) })
}
