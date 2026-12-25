package machine

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"patrol/sdk"
	"patrol/sdk/machine"
)

const (
	pinTemperature = "temperature"
	pinTitle       = "CPU"

	size1x1 = "1x1"
	size2x1 = "2x1"
	size4x2 = "4x2"

	// pinSamples are the samples a pin looks back over.
	pinSamples = 3
)

// temperature is the pin of the newest reading of the hottest CPU sensor that is still current.
func (m *Machine) temperature(ctx context.Context, _ string) (sdk.PinBody, error) {
	list, err := machine.NewRepository(m.h.Store(Name).Read()).Recent(ctx, pinSamples)
	if err != nil {
		return sdk.PinBody{}, err
	}

	last := machine.LastHost(list)
	head := sdk.PinHead{Title: pinTitle}

	if last == nil || time.Since(last.At) >= machine.StaleAfter {
		return sdk.PinBody{Tone: sdk.ToneIdle, Head: head, Parts: noReading(list, last)}, nil
	}

	m.expire(last.At.Add(machine.StaleAfter))

	tone := m.tempTone(last.Host)

	return sdk.PinBody{Tone: tone, Head: head, Parts: m.reading(last, tone)}, nil
}

// expire has the pins rebuilt at the time.
func (m *Machine) expire(at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.stale != nil {
		m.stale.Stop()
	}

	m.stale = time.AfterFunc(time.Until(at), func() { sdk.PushPins(m.h) })
}

// tempTone is no tone well under the limit, work near it and fail over it, as thermal judges.
func (m *Machine) tempTone(h *machine.Host) string {
	switch {
	case h.Hottest() > float64(m.c.TempStop):
		return sdk.ToneFail
	case h.NearStop(m.c.TempStop):
		return sdk.ToneWork
	}

	return ""
}

// reading are the parts of a current sample; the line leads, as the sidebar row takes the first one.
func (m *Machine) reading(s *machine.Sample, tone string) []sdk.PinPart {
	h := s.Host
	degrees := int(math.Round(h.Hottest()))

	count := sdk.PinCount(degrees, tone, "°C")
	share := 0

	if m.c.TempStop > 0 {
		share = min(int(math.Round(h.Hottest()*percent/float64(m.c.TempStop))), percent)
	}

	parts := []sdk.PinPart{
		sdk.PinLine(sdk.PinSpan{Text: fmt.Sprintf("%d°C", degrees), Tone: tone}).On(size2x1, size4x2),
		count.On(size1x1),
		sdk.PinMeter(sdk.PinGauge{Label: fmt.Sprintf("of %d°C", m.c.TempStop), Percent: share, Tone: tone}),
	}

	if h.CPUMax > 0 {
		parts = append(parts, sdk.PinText(fmt.Sprintf("average %.0f°C", h.CPUTemp)))
	}

	if len(h.Fans) > 0 {
		rpm := make([]string, len(h.Fans))
		for i := range h.Fans {
			rpm[i] = fmt.Sprintf("%.0f", h.Fans[i].RPM)
		}

		parts = append(parts, sdk.PinText("fans "+strings.Join(rpm, " · ")+" rpm"))
	}

	return append(parts,
		sdk.PinText(fmt.Sprintf("system %.0f W", h.SysPower)),
		sdk.PinLine(sdk.PinSpan{Text: "seen ", Age: s.At.Unix()}).Muted().InPeek())
}

// noReading are the parts without a current temperature; two lines, or the page drops the 4x2 size.
func noReading(list []machine.Sample, last *machine.Sample) []sdk.PinPart {
	why := sdk.PinText("waiting for the first sample")

	switch {
	case last != nil:
		why = sdk.PinLine(sdk.PinSpan{Text: "last reading ", Age: last.At.Unix()})
	case len(list) > 0:
		why = sdk.PinText("macmon gave no reading")
	}

	return []sdk.PinPart{sdk.PinText("no reading"), why.Muted()}
}
