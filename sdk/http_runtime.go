package sdk

import (
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// startHTTP 在准备阶段启动已声明的 Listener；零路由时不占用端口。
func (l launch) startHTTP(boot *pb.Bootstrap) error {
	if l.http == nil {
		return nil
	}
	return l.http.start(boot)
}

// reportHTTP 在已有 Listener 时登记其端点。
func (l launch) reportHTTP(reg *pb.Register) {
	if l.http != nil {
		l.http.report(reg)
	}
}

// closeHTTP 在截止时间内关闭本次启动的 Listener。
func (l launch) closeHTTP(deadline time.Time) {
	if l.http != nil {
		l.http.close(deadline)
	}
}
