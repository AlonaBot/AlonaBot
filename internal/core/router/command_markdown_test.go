package router

import (
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/proto"
)

func TestInlineCodeEscapesBackticksAndNewlines(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "/help [plugin]", want: "`/help [plugin]`"},
		{in: "a`b", want: "``a`b``"},
		{in: "`cmd`", want: "`` `cmd` ``"},
		{in: "line1\nline2", want: "`line1 line2`"},
	}
	for _, tc := range tests {
		if got := inlineCode(tc.in); got != tc.want {
			t.Fatalf("inlineCode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCommandUsageReturnsMarkdownByDefault(t *testing.T) {
	c := candidate{
		pluginID: "demo",
		route: &pb.RouteDescriptor{
			RouteId: "cmd.echo",
			Kind:    pb.RouteKind_ROUTE_KIND_COMMAND,
			Spec: &pb.RouteDescriptor_Command{
				Command: &pb.CommandSpec{
					Match: pb.CommandMatch_COMMAND_MATCH_PATH,
					Path:  []string{"echo"},
					Params: []*pb.CommandParam{
						{Name: "text", Type: pb.ParamType_PARAM_TYPE_STRING, Required: true},
					},
				},
			},
		},
	}
	ev := &pb.Event{Actor: &pb.Actor{Locale: proto.String("zh-CN")}}

	got, asMarkdown, err := commandUsage(c, ev, "/")
	if err != nil {
		t.Fatalf("commandUsage returned error: %v", err)
	}
	if !asMarkdown {
		t.Fatal("expected default command usage to be marked as markdown")
	}
	if want := "用法：`/echo <text>`"; got != want {
		t.Fatalf("commandUsage = %q, want %q", got, want)
	}
}
