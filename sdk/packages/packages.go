// Package packages lists, installs and updates components from GitHub.
//
// [List], [Install] and [Update] require the context of an active handler whose parent
// event actor is a Core administrator.
//
// See [Manage components as an administrator].
//
// [Manage components as an administrator]: https://alonabot.github.io/en/docs/advanced/packages#list-and-install-components
package packages

import (
	"context"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Info describes an installed component and its enabled state.
type Info struct {
	ID, Name, Version, Source string
	Role                      manifest.Role
	Enabled                   bool
}

// List returns installed components sorted by ID.
//
//	installed, err := packages.List(ctx)
//
// Pass an active handler context. A missing active invocation returns
// [errcode.FailedPrecondition]. Core rejects a non-admin actor with
// [errcode.PermissionDenied].
func List(ctx context.Context) ([]Info, error) {
	if _, active := registry.Parent(ctx); !active {
		return nil, errcode.FailedPrecondition.New("package list requires an active handler context")
	}
	result, err := registry.Proto[*pb.PackageListRequest, *pb.PackageListResponse](wire.ServicePackageList).Call(ctx, &pb.PackageListRequest{})
	if err != nil {
		return nil, err
	}
	entries := make([]Info, 0, len(result.GetPackages()))
	for _, info := range result.GetPackages() {
		entries = append(entries, fromProto(info))
	}
	return entries, nil
}

// Install installs a component from a GitHub release and returns its record and affected component IDs.
//
//	installed, affected, err := packages.Install(ctx, "owner/repo")
//
// source accepts owner/repo or a GitHub repository URL. Use owner/repo for older Core versions.
// The admin call authorizes initial trust of
// that source and same-role replacement where applicable. A missing active
// invocation returns [errcode.FailedPrecondition], and a non-admin actor is
// denied. Keep the returned record and affected IDs when an error accompanies them.
func Install(ctx context.Context, source string) (Info, []string, error) {
	if _, active := registry.Parent(ctx); !active {
		return Info{}, nil, errcode.FailedPrecondition.New("package install requires an active handler context")
	}
	result, err := registry.Proto[*pb.PackageInstallRequest, *pb.PackageInstallResponse](wire.ServicePackageInstall).Call(ctx, &pb.PackageInstallRequest{Source: source})
	return fromProto(result.GetPackage()), result.GetAffected(), err
}

// Update updates an installed component to the latest GitHub release and returns its record.
//
//	updated, affected, err := packages.Update(ctx, "alonabot-plugin-example")
//
// If the component is already up to date, Update leaves it running and returns
// its current record. Compare Version with the record from [List] to detect a
// change. Update returns [errcode.FailedPrecondition] if the latest release is
// older than the installed version, if the component is part of the current
// call chain, or if another management operation is in progress. The same code
// with affected component IDs means that the new version would break those
// components. A record returned with an error shows the version now installed.
//
// Core waits for the component to finish its current events before it restarts
// the component. A missing active invocation returns
// [errcode.FailedPrecondition], and a non-admin actor is denied.
func Update(ctx context.Context, id string) (Info, []string, error) {
	if _, active := registry.Parent(ctx); !active {
		return Info{}, nil, errcode.FailedPrecondition.New("package update requires an active handler context")
	}
	result, err := registry.Proto[*pb.PackageUpdateRequest, *pb.PackageUpdateResponse](wire.ServicePackageUpdate).Call(ctx, &pb.PackageUpdateRequest{Id: id})
	return fromProto(result.GetPackage()), result.GetAffected(), err
}

// fromProto projects a package record into SDK fields.
func fromProto(info *pb.PackageInfo) Info {
	return Info{ID: info.GetId(), Name: info.GetName(), Version: info.GetVersion(), Role: manifest.Role(info.GetRole()), Enabled: info.GetEnabled(), Source: info.GetSource()}
}
