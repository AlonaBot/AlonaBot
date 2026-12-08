package sdk

import (
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// startHTTP starts the listener during preparation when there are registered routes.
func (l launch) startHTTP(boot *pb.Bootstrap) error {
	if l.http == nil {
		return nil
	}
	return l.http.start(boot)
}

// reportHTTP records the bound HTTP endpoint if this launch has a listener.
func (l launch) reportHTTP(reg *pb.Register) {
	if l.http != nil {
		l.http.report(reg)
	}
}

// closeHTTP closes the launch's listener within the given deadline.
func (l launch) closeHTTP(deadline time.Time) {
	if l.http != nil {
		l.http.close(deadline)
	}
}
