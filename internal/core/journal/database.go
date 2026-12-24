package journal

import (
	"context"
	"errors"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/candidate"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// databaseSource 返回候选应复制数据库的来源代次；该代次提交时没有数据库则返回空串。
// 以提交记录为准，不看文件是否存在，避免数据库丢失时用空库替换原有数据。
func databaseSource(records []component.Journal, generation string) string {
	for _, record := range records {
		if record.Phase == component.JournalCommitted && record.NewGeneration == generation && record.DatabasePath == "" {
			return ""
		}
	}
	return generation
}

// prepareDatabase 登记本操作取得的 SQLite 路径，失败时保留尚需回收的资源。
// 仅在准备成功时写入 Bootstrap 的 SqlitePath。
func (o *Orchestrator) prepareDatabase(ctx context.Context, r *PreparedCandidate, descriptor *pb.DatabaseDescriptor, source string) error {
	if descriptor.GetBackend() != pb.DatabaseBackend_DATABASE_BACKEND_SQLITE {
		return nil
	}
	database, err := candidate.PrepareDatabase(ctx, candidate.Request{
		PluginID: r.record.PluginID, PluginDir: r.pluginDir, Reason: descriptor.GetActivationReason(),
		FromGeneration: source, NewGeneration: r.Generation,
	})
	if database == nil {
		return err
	}
	r.Database = database
	r.record.DatabasePath = database.DatabasePath
	if saveErr := o.save(context.WithoutCancel(ctx), r, component.JournalStoppedOld); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	if err != nil {
		return err
	}
	descriptor.SqlitePath = database.DatabasePath
	return nil
}
