package task

import (
	"context"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// State reports whether a static job is paused and its dispatch times in this Core run.
type State struct {
	Paused         bool
	LastAt, NextAt *time.Time // Nil means absent. LastAt resets on restart; NextAt is absent while paused.
}

// Pause stops future dispatch of a static job without canceling an in-flight handler.
//
//	err := task.Pause(ctx, "cleanup")
//
// jobID must name a static job in the caller's current registration.
// A missing job returns NOT_FOUND. See [Pause fixed tasks].
//
// [Pause fixed tasks]: https://alonabot.github.io/en/docs/advanced/schedule#pause-fixed-tasks
func Pause(ctx context.Context, jobID string) error {
	_, err := registry.Proto[*pb.JobPauseRequest, *pb.JobPauseResponse](wire.ServiceJobPause).Call(ctx, &pb.JobPauseRequest{JobId: jobID})
	return err
}

// Resume resumes future dispatch of a static job. Interval jobs keep their saved schedule origin.
//
//	err := task.Resume(ctx, "cleanup")
//
// jobID must name a static job in the caller's current registration.
// A missing job returns NOT_FOUND. See [Pause fixed tasks].
//
// [Pause fixed tasks]: https://alonabot.github.io/en/docs/advanced/schedule#pause-fixed-tasks
func Resume(ctx context.Context, jobID string) error {
	_, err := registry.Proto[*pb.JobResumeRequest, *pb.JobResumeResponse](wire.ServiceJobResume).Call(ctx, &pb.JobResumeRequest{JobId: jobID})
	return err
}

// Status reports the pause state and dispatch times of a static job.
//
//	state, err := task.Status(ctx, "cleanup")
//
// jobID must name a static job in the caller's current registration.
// A missing job returns NOT_FOUND. See [Pause fixed tasks].
//
// [Pause fixed tasks]: https://alonabot.github.io/en/docs/advanced/schedule#pause-fixed-tasks
func Status(ctx context.Context, jobID string) (State, error) {
	response, err := registry.Proto[*pb.JobStatusRequest, *pb.JobStatusResponse](wire.ServiceJobStatus).Call(ctx, &pb.JobStatusRequest{JobId: jobID})
	if err != nil {
		return State{}, err
	}
	return State{Paused: response.Paused, LastAt: optionalTaskTime(response.LastAtUnixMs), NextAt: optionalTaskTime(response.NextAtUnixMs)}, nil
}
