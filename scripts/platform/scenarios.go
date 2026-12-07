package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// prepareScenarios 准备恢复场景所需的工作目录和组件产物。
func (r *report) prepareScenarios(ctx context.Context, opt options) (*scenarioEvidence, error) {
	// 1. 定位 fixture 入口并从候选二进制读取源码修订号。
	source, err := filepath.EvalSymlinks(opt.scenarios)
	if err != nil {
		return nil, err
	}
	fixtures := &scenarioEvidence{
		SourceRoot: filepath.Dir(filepath.Dir(source)), Runner: filepath.Join(source, "run.py"),
		BuildFlags: os.Getenv("GOFLAGS"),
	}
	r.Recovery = fixtures

	for _, setting := range r.Core.Settings {
		if setting.Key == "vcs.revision" {
			fixtures.CandidateRevision = setting.Value
		}
	}
	if err := r.step("scenario_source", func(*stepResult) error {
		if fixtures.CandidateRevision == "" {
			return errors.New("recovery fixture provenance requires candidate vcs.revision build metadata")
		}
		return nil
	}); err != nil {
		return nil, err
	}

	// 2. 核对 fixture 源码与候选修订号一致，再记录运行工具的版本。
	if err := r.command(ctx, "scenario_source_head", "git", "-C", fixtures.SourceRoot, "rev-parse", "HEAD"); err != nil {
		return nil, err
	}
	fixtures.SourceHead = strings.TrimSpace(r.Steps[len(r.Steps)-1].Output)
	if err := r.command(ctx, "scenario_candidate_source", "git", "-C", fixtures.SourceRoot, "diff", "--exit-code", fixtures.CandidateRevision, "--", "cmd", "internal", "sdk", "contracts", "go.mod", "go.sum"); err != nil {
		return nil, err
	}

	for _, command := range [][]string{{"go", "version"}, {"uv", "--version"}} {
		if err := r.command(ctx, "scenario_"+command[0]+"_version", command...); err != nil {
			return nil, err
		}
	}
	return fixtures, nil
}

type scenarioEvidence struct {
	SourceRoot        string         `json:"source_root"`
	SourceHead        string         `json:"source_head"`
	CandidateRevision string         `json:"candidate_revision"`
	Runner            string         `json:"runner"`
	Executor          string         `json:"executor"`
	BuildFlags        string         `json:"build_go_flags"`
	RunFlags          string         `json:"run_go_flags"`
	BuildDirectories  []string       `json:"build_directories"`
	Binaries          []candidate    `json:"binaries"`
	Runs              []*scenarioRun `json:"runs"`
}

type scenarioRun struct {
	Name        string          `json:"name"`
	Directory   string          `json:"directory"`
	Inputs      json.RawMessage `json:"inputs,omitempty"`
	Events      string          `json:"events_jsonl"` // 原始 JSONL 完整保留，故障留下的部分行也可读取。
	Log         string          `json:"go_test_log"`
	PassedTests []string        `json:"passed_tests"`
}

// collectScenario 读取场景结果并登记执行证据。
func (r *report) collectScenario(run *scenarioRun, tests []string) error {
	return r.step("scenario_"+run.Name+"_evidence", func(step *stepResult) error {
		// 1. 保存场景输入、事件和日志证据，保留各自的读取错误。
		evidence := filepath.Join(run.Directory, "scenario-evidence")
		inputs, inputErr := os.ReadFile(filepath.Join(evidence, "inputs.json"))
		step.Output = string(inputs)
		if inputErr == nil {
			if json.Valid(inputs) {
				run.Inputs = inputs
			} else {
				inputErr = errors.New("invalid scenario inputs JSON; original bytes are in step output")
			}
		}

		events, eventErr := os.ReadFile(filepath.Join(evidence, "events.jsonl"))
		run.Events = string(events)
		run.Log = filepath.Join(evidence, "go-test.log")
		log, logErr := os.ReadFile(run.Log)

		// 2. 在日志中核对指定测试和工作目录；证据读取与断言错误归并返回。
		var assertions []error
		for _, test := range tests {
			if strings.Contains(string(log), "--- PASS: "+test+" (") {
				run.PassedTests = append(run.PassedTests, test)
			} else {
				assertions = append(assertions, fmt.Errorf("missing successful scenario test %s; log: %s", test, run.Log))
			}
		}

		if !strings.Contains(string(log), "Platform test cwd: "+r.Directory+"\n") {
			assertions = append(assertions, fmt.Errorf("scenario did not report the independent working directory %s", r.Directory))
		}
		return errors.Join(inputErr, eventErr, logErr, errors.Join(assertions...))
	})
}
