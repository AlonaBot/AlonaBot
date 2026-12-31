package component

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Skills lists component skill documents for the active Agent. Pass a listed
// identity to retrieve that revision's files after approval.
//
//	entries, err := component.Skills(ctx, &alonabotv1.ComponentSkillsRequest{Profile: profile})
//
// See [Bundled skills].
//
// [Bundled skills]: https://alonabot.github.io/en/docs/reference/plugin-manifest#skills
func Skills(ctx context.Context, request *pb.ComponentSkillsRequest) ([]*pb.ComponentSkill, error) {
	result, err := registry.Proto[*pb.ComponentSkillsRequest, *pb.ComponentSkillsResponse](wire.ServiceComponentSkills).Call(ctx, request)
	return result.GetSkills(), err
}
