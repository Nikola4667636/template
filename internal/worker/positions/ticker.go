package positions

import "time"

type systemTicker struct {
	ticker *time.Ticker
}

func newTicker(interval time.Duration) ticker {
	return &systemTicker{ticker: time.NewTicker(interval)}
}

func (t *systemTicker) C() <-chan time.Time {
	return t.ticker.C
}

func (t *systemTicker) Stop() {
	t.ticker.Stop()
}
