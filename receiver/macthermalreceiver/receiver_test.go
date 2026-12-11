// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// cspell:ignore xcpm TCXC

package macthermalreceiver

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// All values below are invented; none comes from a real Mac.

// fakeSMC answers keys from a map; a key not in the map is missing on the model.
type fakeSMC struct {
	values  map[string]smcValue
	failKey string
	closed  int
}

func (f *fakeSMC) Read(key string) (smcValue, error) {
	if key == f.failKey {
		return smcValue{}, errors.New("read failed")
	}
	value, ok := f.values[key]
	if !ok {
		return smcValue{}, errKeyMissing
	}
	return value, nil
}

func (f *fakeSMC) Close() error {
	f.closed++
	return nil
}

func sp78(celsius float64) smcValue {
	raw := int16(celsius * 256)
	return smcValue{"sp78", []byte{byte(raw >> 8), byte(raw)}}
}

func fltValue(value float32) smcValue { return smcValue{"flt ", floatBytes(value)} }

func countValue(count byte) smcValue { return smcValue{"ui8 ", []byte{count}} }

// twoFans answers a two fan model with every fan key.
func twoFans() map[string]smcValue {
	values := map[string]smcValue{keyFanCount: countValue(2)}
	for index := range 2 {
		for kind, suffix := range fanKeySuffixes {
			values[fmt.Sprintf("F%d%s", index, suffix)] = fltValue(float32(1000*(index+1)) + float32(len(kind)))
		}
	}
	return values
}

// fakeSysctl answers one sysctl name with a value or an error.
type fakeSysctl struct {
	value uint32
	err   error
	asked []string
}

func (f *fakeSysctl) read(name string) (uint32, error) {
	f.asked = append(f.asked, name)
	return f.value, f.err
}

type fixture struct {
	receiver  *thermalReceiver
	smc       *fakeSMC
	sysctl    *fakeSysctl
	logs      *observer.ObservedLogs
	telemetry *componenttest.Telemetry
	opened    int
	openErr   error
}

func newFixture(t *testing.T, values map[string]smcValue) *fixture {
	t.Helper()
	fx := &fixture{smc: &fakeSMC{values: values}, sysctl: &fakeSysctl{}}
	core, logs := observer.New(zapcore.DebugLevel)
	fx.logs = logs
	fx.telemetry = componenttest.NewTelemetry()
	t.Cleanup(func() { require.NoError(t, fx.telemetry.Shutdown(context.Background())) })
	settings := receivertest.NewNopSettings(NewFactory().Type())
	settings.TelemetrySettings = fx.telemetry.NewTelemetrySettings()
	settings.Logger = zap.New(core)
	open := func() (smcSource, error) {
		fx.opened++
		if fx.openErr != nil {
			return nil, fx.openErr
		}
		return fx.smc, nil
	}
	receiver, err := newReceiver(settings, NewFactory().CreateDefaultConfig().(*Config), consumertest.NewNop(), open, fx.sysctl.read)
	require.NoError(t, err)
	fx.receiver = receiver
	return fx
}

func (fx *fixture) warnings() int { return fx.logs.FilterLevelExact(zapcore.WarnLevel).Len() }

// missingCounts sums the keys-missing counter by key attribute.
func (fx *fixture) missingCounts(t *testing.T) map[string]int64 {
	t.Helper()
	counts := map[string]int64{}
	metric, err := fx.telemetry.GetMetric(counterKeysMissing)
	if err != nil && strings.Contains(err.Error(), "not found") {
		return counts
	}
	require.NoError(t, err)
	sum, ok := metric.Data.(metricdata.Sum[int64])
	require.True(t, ok)
	for _, point := range sum.DataPoints {
		key, _ := point.Attributes.Value("key")
		counts[key.AsString()] += point.Value
	}
	return counts
}

func points(t *testing.T, md pmetric.Metrics, name string) []pmetric.NumberDataPoint {
	t.Helper()
	var out []pmetric.NumberDataPoint
	for resource := range md.ResourceMetrics().Len() {
		scopes := md.ResourceMetrics().At(resource).ScopeMetrics()
		for scope := range scopes.Len() {
			assert.Equal(t, scopeName, scopes.At(scope).Scope().Name())
			metrics := scopes.At(scope).Metrics()
			for index := range metrics.Len() {
				if metrics.At(index).Name() == name {
					dps := metrics.At(index).Gauge().DataPoints()
					for p := range dps.Len() {
						out = append(out, dps.At(p))
					}
				}
			}
		}
	}
	return out
}

func pointAttribute(point pmetric.NumberDataPoint, key string) string {
	value, _ := point.Attributes().Get(key)
	return value.Str()
}

func TestScrape_TwoFans_GivesSpeedPointsForEachIndexAndKind(t *testing.T) {
	fx := newFixture(t, twoFans())

	got := points(t, fx.receiver.scrape(time.Unix(1700000000, 0)), metricFanSpeed)

	require.Len(t, got, 8)
	seen := map[string]float64{}
	for _, point := range got {
		seen[pointAttribute(point, "fan.index")+"/"+pointAttribute(point, "fan.kind")] = point.DoubleValue()
	}
	for _, index := range []string{"0", "1"} {
		for _, kind := range []string{"actual", "min", "max", "target"} {
			assert.Contains(t, seen, index+"/"+kind)
		}
	}
	assert.Equal(t, 1006.0, seen["0/actual"])
	assert.Equal(t, 2003.0, seen["1/min"])
	for key := range fx.missingCounts(t) {
		assert.NotContains(t, key, "F", "no fan key is missing: %s", key)
	}
}

func TestScrape_FanUnitIsRevolutionsPerMinute(t *testing.T) {
	fx := newFixture(t, twoFans())

	md := fx.receiver.scrape(time.Now())

	metric := md.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0)
	assert.Equal(t, metricFanSpeed, metric.Name())
	assert.Equal(t, "{rpm}", metric.Unit())
}

func TestScrape_NoFan_GivesNoSpeedPoint(t *testing.T) {
	for name, values := range map[string]map[string]smcValue{
		"zero fans":         {keyFanCount: countValue(0)},
		"no fan count key":  {},
		"unreadable count":  {keyFanCount: {"spc3", []byte{1}}},
		"fan count too big": {keyFanCount: countValue(200)},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t, values)
			assert.Empty(t, points(t, fx.receiver.scrape(time.Now()), metricFanSpeed))
		})
	}
}

func TestScrape_ModelWithoutAFan_CountsNoFanKey(t *testing.T) {
	fx := newFixture(t, map[string]smcValue{keyFanCount: countValue(0)})

	fx.receiver.scrape(time.Now())

	assert.NotContains(t, fx.missingCounts(t), keyFanCount)
}

func TestScrape_TemperaturesAndPower_GiveEachPoint(t *testing.T) {
	values := map[string]smcValue{
		keyFanCount:      countValue(0),
		dieKeys[0]:       sp78(61.5),
		packageKeys[0]:   sp78(64),
		proximityKeys[0]: sp78(42.5),
		powerKeys[0]:     fltValue(38.2),
		highSideKeys[0]:  fltValue(120),
	}
	fx := newFixture(t, values)

	md := fx.receiver.scrape(time.Now())

	temps := points(t, md, metricCPUTemperature)
	require.Len(t, temps, 3)
	bySensor := map[string]float64{}
	for _, point := range temps {
		bySensor[pointAttribute(point, "sensor")] = point.DoubleValue()
	}
	assert.Equal(t, map[string]float64{"die": 61.5, "package": 64, "proximity": 42.5}, bySensor)
	power := points(t, md, metricPackagePower)
	require.Len(t, power, 1)
	assert.InDelta(t, 38.2, power[0].DoubleValue(), 1e-4)
	highSide := points(t, md, metricCPUPower)
	require.Len(t, highSide, 1)
	assert.Equal(t, 120.0, highSide[0].DoubleValue())
	assert.Empty(t, fx.missingCounts(t))
}

func TestScrape_ProximityAndHighSideKeysAlone_GiveNoDiePackageOrPackagePower(t *testing.T) {
	fx := newFixture(t, map[string]smcValue{keyFanCount: countValue(0), "TC0P": sp78(42), "PC0R": fltValue(118)})

	md := fx.receiver.scrape(time.Now())

	temps := points(t, md, metricCPUTemperature)
	require.Len(t, temps, 1)
	assert.Equal(t, "proximity", pointAttribute(temps[0], "sensor"))
	require.Len(t, points(t, md, metricCPUPower), 1)
	assert.Empty(t, points(t, md, metricPackagePower), "the high side rail is not package power")
	assert.Equal(t, map[string]int64{dieKeys[0]: 1, packageKeys[0]: 1, powerKeys[0]: 1}, fx.missingCounts(t))
}

func TestScrape_NegativeHighSidePowerIsNotAnAnswer(t *testing.T) {
	fx := newFixture(t, map[string]smcValue{keyFanCount: countValue(0), highSideKeys[0]: fltValue(-1)})

	assert.Empty(t, points(t, fx.receiver.scrape(time.Now()), metricCPUPower))
	assert.Equal(t, int64(1), fx.missingCounts(t)[highSideKeys[0]])
}

func TestScrape_TemperatureAndPowerUnits(t *testing.T) {
	fx := newFixture(t, map[string]smcValue{dieKeys[0]: sp78(50), powerKeys[0]: fltValue(10), highSideKeys[0]: fltValue(90)})

	md := fx.receiver.scrape(time.Now())

	units := map[string]string{}
	metrics := md.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	for index := range metrics.Len() {
		units[metrics.At(index).Name()] = metrics.At(index).Unit()
	}
	assert.Equal(t, "Cel", units[metricCPUTemperature])
	assert.Equal(t, "W", units[metricPackagePower])
	assert.Equal(t, "W", units[metricCPUPower])
}

func TestScrape_LaterKeyOfAMetricAnswersWhenTheFirstIsMissing(t *testing.T) {
	fx := newFixture(t, map[string]smcValue{keyFanCount: countValue(0), dieKeys[1]: sp78(55), powerKeys[1]: fltValue(20), proximityKeys[0]: sp78(40), highSideKeys[0]: fltValue(80)})

	md := fx.receiver.scrape(time.Now())

	require.Len(t, points(t, md, metricCPUTemperature), 2)
	assert.Equal(t, 55.0, points(t, md, metricCPUTemperature)[0].DoubleValue())
	require.Len(t, points(t, md, metricPackagePower), 1)
	assert.Equal(t, map[string]int64{packageKeys[0]: 1}, fx.missingCounts(t))
}

func TestScrape_MissingTargetAndPackagePowerKeys_CountTwoAndEmitTheRest(t *testing.T) {
	fx := newFixture(t, map[string]smcValue{
		keyFanCount:    countValue(1),
		"F0Ac":         fltValue(1200),
		"F0Mn":         fltValue(500),
		"F0Mx":         fltValue(2500),
		dieKeys[0]:     sp78(60),
		packageKeys[0]: sp78(62),
		"TC0P":         sp78(41),
		"PC0R":         fltValue(100),
	})

	md := fx.receiver.scrape(time.Now())

	assert.Len(t, points(t, md, metricFanSpeed), 3)
	assert.Len(t, points(t, md, metricCPUTemperature), 3)
	assert.Len(t, points(t, md, metricCPUPower), 1)
	assert.Empty(t, points(t, md, metricPackagePower))
	assert.Equal(t, map[string]int64{"F0Tg": 1, powerKeys[0]: 1}, fx.missingCounts(t))
	assert.Zero(t, fx.warnings(), "a missing key is a count, not a warning")
}

func TestScrape_MissingKeyCountsAgainOnEveryScrape(t *testing.T) {
	fx := newFixture(t, map[string]smcValue{keyFanCount: countValue(0)})

	fx.receiver.scrape(time.Now())
	fx.receiver.scrape(time.Now())

	assert.Equal(t, int64(2), fx.missingCounts(t)[dieKeys[0]])
}

func TestScrape_ImplausibleTemperatureIsNotAnAnswer(t *testing.T) {
	for name, celsius := range map[string]float64{"negative sentinel": -36.9, "zero": 0, "too hot": 200} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t, map[string]smcValue{keyFanCount: countValue(0), dieKeys[0]: sp78(celsius)})

			md := fx.receiver.scrape(time.Now())

			assert.Empty(t, points(t, md, metricCPUTemperature))
			assert.Equal(t, int64(1), fx.missingCounts(t)[dieKeys[0]])
		})
	}
}

func TestScrape_NegativePowerIsNotAnAnswer(t *testing.T) {
	fx := newFixture(t, map[string]smcValue{keyFanCount: countValue(0), powerKeys[0]: fltValue(-3)})

	assert.Empty(t, points(t, fx.receiver.scrape(time.Now()), metricPackagePower))
	assert.Equal(t, int64(1), fx.missingCounts(t)[powerKeys[0]])
}

func TestScrape_ThermalLevel_GivesTheSysctlValue(t *testing.T) {
	for _, level := range []uint32{0, 3} {
		fx := newFixture(t, nil)
		fx.sysctl.value = level

		got := points(t, fx.receiver.scrape(time.Now()), metricThermalLevel)

		require.Len(t, got, 1)
		assert.Equal(t, int64(level), got[0].IntValue())
		assert.Equal(t, []string{"machdep.xcpm.cpu_thermal_level"}, fx.sysctl.asked)
		assert.Zero(t, fx.warnings())
	}
}

func TestScrape_ThermalLevelReadError_GivesNoPointAndOneWarning(t *testing.T) {
	fx := newFixture(t, nil)
	fx.sysctl.err = errors.New("unknown oid")

	for range 3 {
		assert.Empty(t, points(t, fx.receiver.scrape(time.Now()), metricThermalLevel))
	}
	assert.Equal(t, 1, fx.warnings(), "no repeat while the read keeps failing")

	fx.sysctl.err = nil
	assert.Len(t, points(t, fx.receiver.scrape(time.Now()), metricThermalLevel), 1)
	fx.sysctl.err = errors.New("again")
	fx.receiver.scrape(time.Now())
	assert.Equal(t, 2, fx.warnings(), "a failure after recovery warns again")
}

func TestScrape_SMCCannotBeOpened_GivesNoSMCPointOneWarningAndRetries(t *testing.T) {
	fx := newFixture(t, twoFans())
	fx.openErr = errors.New("service not found")
	fx.sysctl.value = 1

	first := fx.receiver.scrape(time.Now())
	second := fx.receiver.scrape(time.Now())

	for _, md := range []pmetric.Metrics{first, second} {
		assert.Empty(t, points(t, md, metricFanSpeed))
		assert.Empty(t, points(t, md, metricCPUTemperature))
		assert.Len(t, points(t, md, metricThermalLevel), 1, "the sysctl level does not need the SMC")
	}
	assert.Equal(t, 2, fx.opened, "every scrape tries to open again")
	assert.Equal(t, 1, fx.warnings())

	fx.openErr = nil
	assert.Len(t, points(t, fx.receiver.scrape(time.Now()), metricFanSpeed), 8)
	assert.Equal(t, 3, fx.opened)
}

func TestScrape_ReadFailure_GivesNoSMCPointClosesTheSourceAndOpensAgain(t *testing.T) {
	fx := newFixture(t, twoFans())
	fx.smc.failKey = keyFanCount

	md := fx.receiver.scrape(time.Now())

	assert.Empty(t, points(t, md, metricFanSpeed))
	assert.Equal(t, 1, fx.smc.closed)
	assert.Equal(t, 1, fx.warnings())
	assert.Empty(t, fx.missingCounts(t), "a failed read is not a missing key")

	fx.smc.failKey = ""
	assert.Len(t, points(t, fx.receiver.scrape(time.Now()), metricFanSpeed), 8)
	assert.Equal(t, 2, fx.opened)
}

func TestScrape_OpensTheSourceOnceWhileReadsWork(t *testing.T) {
	fx := newFixture(t, twoFans())

	fx.receiver.scrape(time.Now())
	fx.receiver.scrape(time.Now())

	assert.Equal(t, 1, fx.opened)
}

func TestShutdown_ClosesAnOpenSource(t *testing.T) {
	fx := newFixture(t, twoFans())
	fx.receiver.scrape(time.Now())

	require.NoError(t, fx.receiver.Shutdown(context.Background()))

	assert.Equal(t, 1, fx.smc.closed)
}

func TestStartShutdown_DeliversMetrics(t *testing.T) {
	sink := new(consumertest.MetricsSink)
	settings := receivertest.NewNopSettings(NewFactory().Type())
	fake := &fakeSMC{values: twoFans()}
	sysctl := &fakeSysctl{value: 2}
	receiver, err := newReceiver(settings, NewFactory().CreateDefaultConfig().(*Config), sink,
		func() (smcSource, error) { return fake, nil }, sysctl.read)
	require.NoError(t, err)

	require.NoError(t, receiver.Start(context.Background(), componenttest.NewNopHost()))
	require.Eventually(t, func() bool { return sink.DataPointCount() >= 9 }, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, receiver.Shutdown(context.Background()))
}

func TestOpenIOKitSMCOffDarwin_Fails(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("the real reader runs on this OS")
	}
	_, err := openIOKitSMC()
	assert.ErrorContains(t, err, "needs a macOS build with cgo")
}

// The die keys of the Mac Pro read as placeholders; the CPU PECI key answers there.
func TestScrape_MacProCandidateKeyGivesTheDieTemperatureWhenThePlaceholderKeysDoNot(t *testing.T) {
	fx := newFixture(t, map[string]smcValue{
		keyFanCount: countValue(0), dieKeys[0]: sp78(-127), dieKeys[1]: sp78(-127), dieKeys[2]: sp78(-127), dieKeys[3]: sp78(58.5),
	})

	md := fx.receiver.scrape(time.Now())

	require.Len(t, points(t, md, metricCPUTemperature), 1)
	assert.Equal(t, 58.5, points(t, md, metricCPUTemperature)[0].DoubleValue())
	assert.NotContains(t, fx.missingCounts(t), dieKeys[0])
}

func TestScrape_NoDieKeyAnswering_CountsTheFirstDieKeyOnly(t *testing.T) {
	fx := newFixture(t, map[string]smcValue{keyFanCount: countValue(0)})

	fx.receiver.scrape(time.Now())

	assert.Equal(t, int64(1), fx.missingCounts(t)["TC0D"])
	assert.NotContains(t, fx.missingCounts(t), "TCXC")
}
