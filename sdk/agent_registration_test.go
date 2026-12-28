package sdk

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/agent/hook"
	"github.com/AlonaBot/AlonaBot/sdk/agent/hook/compact"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// TestAgentHookRegistration verifies default names, optional .ID suffixes, priorities,
// optional flags, duplicate diagnostics and invalid IDs across Plugin and SubPlugin.
func TestAgentHookRegistration(t *testing.T) {
	t.Run("all ten stages default names on Plugin and SubPlugin", func(t *testing.T) {
		p := NewPlugin()
		p.binding.Resources.InferSchemas = true
		p.binding.Resources.ServiceSchemas = map[string][]byte{}
		p.BeforeAgentRun().Priority(-1).Handle(func(*AgentHookContext, hook.RunInput) (hook.RunPatch, error) {
			return hook.RunPatch{}, nil
		})
		p.BeforeAgentRequest().Optional().Handle(func(*AgentHookContext, hook.RequestInput) (hook.RequestPatch, error) {
			return hook.RequestPatch{}, nil
		})
		p.RewriteAgentResponse().Handle(func(*AgentHookContext, hook.ResponseInput) (hook.ResponsePatch, error) {
			return hook.ResponsePatch{}, nil
		})
		p.RewriteAgentStream().Handle(func(*AgentHookContext, hook.StreamInput) (hook.StreamPatch, error) {
			return hook.StreamPatch{}, nil
		})
		p.BeforeAgentToolCall().Handle(func(*AgentHookContext, hook.ToolCallInput) (hook.ToolCallPatch, error) {
			return hook.ToolCallPatch{}, nil
		})
		p.AfterAgentToolCall().Handle(func(*AgentHookContext, hook.ToolResultInput) (hook.ToolResultPatch, error) {
			return hook.ToolResultPatch{}, nil
		})
		p.BeforeAgentCompact().Handle(func(*AgentHookContext, compact.Input) (compact.Patch, error) {
			return compact.Patch{}, nil
		})
		p.OnAgentResponse().Handle(func(*AgentHookContext, hook.ResponseOutcome) error { return nil })
		p.AfterAgentRun().Priority(5).Optional().Handle(func(*AgentHookContext, hook.RunOutcome) error { return nil })
		p.AfterAgentCompact().Handle(func(*AgentHookContext, compact.Outcome) error { return nil })

		sub := p.Sub("ext")
		sub.BeforeAgentRequest().ID("memory").Handle(func(*AgentHookContext, hook.RequestInput) (hook.RequestPatch, error) {
			return hook.RequestPatch{}, nil
		})
		sub.AfterAgentRun().ID("memory").Handle(func(*AgentHookContext, hook.RunOutcome) error { return nil })

		reg, err := collect(p)
		if err != nil {
			t.Fatalf("collect failed: %v", err)
		}

		want := map[string]struct {
			priority int32
			optional bool
			subID    string
		}{
			"agent.hook.beforerun":            {priority: -1},
			"agent.hook.beforerequest":        {optional: true},
			"agent.hook.rewriteresponse":      {},
			"agent.hook.rewritestream":        {},
			"agent.hook.beforetoolcall":       {},
			"agent.hook.aftertoolcall":        {},
			"agent.hook.beforecompact":        {},
			"agent.hook.onresponse":           {},
			"agent.hook.afterrun":             {priority: 5, optional: true},
			"agent.hook.aftercompact":         {},
			"agent.hook.beforerequest.memory": {subID: "ext"},
			"agent.hook.afterrun.memory":      {subID: "ext"},
		}
		if len(reg.services) != len(want) {
			t.Fatalf("got %d services, want %d", len(reg.services), len(want))
		}
		for _, svc := range reg.services {
			spec := svc.Descriptor.GetService()
			name := spec.GetServiceName()
			expected, ok := want[name]
			if !ok {
				t.Fatalf("unexpected service name %q", name)
			}
			if svc.Descriptor.GetRouteId() != "svc."+name {
				t.Fatalf("service %q route_id = %q, want %q", name, svc.Descriptor.GetRouteId(), "svc."+name)
			}
			if svc.Descriptor.GetPriority() != expected.priority {
				t.Fatalf("service %q priority = %d, want %d", name, svc.Descriptor.GetPriority(), expected.priority)
			}
			if spec.GetOptional() != expected.optional {
				t.Fatalf("service %q optional = %v, want %v", name, spec.GetOptional(), expected.optional)
			}
			if !spec.GetReentrant() {
				t.Fatalf("service %q should be reentrant", name)
			}
			if svc.SubID != expected.subID {
				t.Fatalf("service %q subID = %q, want %q", name, svc.SubID, expected.subID)
			}
			delete(want, name)
		}
		if len(want) != 0 {
			t.Fatalf("missing services: %v", want)
		}
	})

	t.Run("duplicate unnamed hook suggests .ID while duplicate RPC does not", func(t *testing.T) {
		p := NewPlugin()
		p.BeforeAgentRequest().Handle(func(*AgentHookContext, hook.RequestInput) (hook.RequestPatch, error) {
			return hook.RequestPatch{}, nil
		})
		p.Sub("dup").BeforeAgentRequest().Handle(func(*AgentHookContext, hook.RequestInput) (hook.RequestPatch, error) {
			return hook.RequestPatch{}, nil
		})
		_, err := collect(p)
		if err == nil || !strings.Contains(err.Error(), "use .ID to distinguish routes") {
			t.Fatalf("expected duplicate agent hook error suggesting .ID, got: %v", err)
		}

		type plainRPCInput struct{}
		type plainRPCOutput struct{}
		plain := NewPlugin()
		m := rpc.JSON[plainRPCInput, plainRPCOutput]("/dup_rpc")
		plain.RPC(m).Handle(func(*RPCContext, plainRPCInput) (plainRPCOutput, error) { return plainRPCOutput{}, nil })
		plain.RPC(m).Handle(func(*RPCContext, plainRPCInput) (plainRPCOutput, error) { return plainRPCOutput{}, nil })
		_, err = collect(plain)
		if err == nil || !strings.Contains(err.Error(), `service "dup_rpc" registered twice`) {
			t.Fatalf("expected duplicate RPC error, got: %v", err)
		}
		if strings.Contains(err.Error(), "use .ID") {
			t.Fatalf("plain RPC duplicate error must not suggest .ID: %v", err)
		}
	})

	t.Run("empty, invalid, overlong and post-Handle IDs are rejected", func(t *testing.T) {
		cases := []struct {
			name  string
			setup func(*Plugin)
			want  string
		}{
			{
				name: "empty explicit ID",
				setup: func(p *Plugin) {
					p.BeforeAgentRequest().ID("").Handle(func(*AgentHookContext, hook.RequestInput) (hook.RequestPatch, error) {
						return hook.RequestPatch{}, nil
					})
				},
				want: "empty ID",
			},
			{
				name: "hyphen in ID",
				setup: func(p *Plugin) {
					p.BeforeAgentRequest().ID("bad-id").Handle(func(*AgentHookContext, hook.RequestInput) (hook.RequestPatch, error) {
						return hook.RequestPatch{}, nil
					})
				},
				want: "invalid service name",
			},
			{
				name: "uppercase in ID",
				setup: func(p *Plugin) {
					p.AfterAgentRun().ID("BadID").Handle(func(*AgentHookContext, hook.RunOutcome) error { return nil })
				},
				want: "invalid service name",
			},
			{
				name: "over 64-byte full service name",
				setup: func(p *Plugin) {
					longID := strings.Repeat("a", 40) // 27-byte prefix + 40 bytes exceeds the 64-byte service name limit.
					p.RewriteAgentResponse().ID(longID).Handle(func(*AgentHookContext, hook.ResponseInput) (hook.ResponsePatch, error) {
						return hook.ResponsePatch{}, nil
					})
				},
				want: "invalid service name",
			},
			{
				name: "ID called after Handle",
				setup: func(p *Plugin) {
					b := p.BeforeAgentRun()
					b.Handle(func(*AgentHookContext, hook.RunInput) (hook.RunPatch, error) { return hook.RunPatch{}, nil })
					b.ID("late")
				},
				want: "invalid Handle sequence",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				p := NewPlugin()
				tc.setup(p)
				_, err := collect(p)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("got error %v, want substring %q", err, tc.want)
				}
			})
		}
	})

	t.Run("checkInjectionPositions enforces Agent capability", func(t *testing.T) {
		changes := []hook.InjectionChange{{Op: hook.Upsert, Scope: hook.Run, Key: "notes", Position: hook.Turn, Text: "memo"}}
		err := checkInjectionPositions(hook.Meta{InjectionPositions: false}, changes)
		var public *errcode.Error
		if !errors.As(err, &public) || public.Code != errcode.FailedPrecondition {
			t.Fatalf("expected FailedPrecondition when InjectionPositions=false, got: %v", err)
		}
		if err := checkInjectionPositions(hook.Meta{InjectionPositions: true}, changes); err != nil {
			t.Fatalf("unexpected error when InjectionPositions=true: %v", err)
		}
	})
}

// TestBeforeEventAndScheduleBuilders verifies BeforeEvent default route IDs,
// duplicate diagnostics and schedule pointer-receiver Handle methods.
func TestBeforeEventAndScheduleBuilders(t *testing.T) {
	p := NewPlugin()
	p.BeforeEvent(event.MessageCreated).Handle(func(c *BeforeEventContext, e *message.CreatedPayload) (*message.CreatedPayload, error) {
		return nil, nil
	})
	p.BeforeEvent(event.MessageCreated).ID("second").Handle(func(c *BeforeEventContext, e *message.CreatedPayload) (*message.CreatedPayload, error) {
		return nil, nil
	})
	p.BeforeEvent(event.BotOnline).Handle(func(c *AccountBeforeEventContext, e *message.BotOnlinePayload) (*message.BotOnlinePayload, error) {
		return nil, nil
	})
	p.Every("tick", time.Minute).Handle(func(*TaskContext) error { return nil })
	p.Cron("daily", "0 9 * * *").Timezone("UTC").Handle(func(*TaskContext) error { return nil })

	reg, err := collect(p)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	wantHooks := map[string]bool{
		"before_event:message.created": true,
		"second":                       true,
		"before_event:bot.online":      true,
	}
	if len(reg.hooks) != len(wantHooks) {
		t.Fatalf("got %d hooks, want %d", len(reg.hooks), len(wantHooks))
	}
	for _, h := range reg.hooks {
		if !wantHooks[h.id] {
			t.Fatalf("unexpected hook route id %q", h.id)
		}
		delete(wantHooks, h.id)
	}
	if len(reg.Schedules) != 2 {
		t.Fatalf("got %d schedules, want 2", len(reg.Schedules))
	}
}
