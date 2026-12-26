package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/why19970628/agent-sdk-go/memory"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/session"
	"github.com/why19970628/agent-sdk-go/skill"
)

func cloneSessionState(in map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(in))
	for k, v := range in {
		cp := make(json.RawMessage, len(v))
		copy(cp, v)
		out[k] = cp
	}
	return out
}

func (r *Runner) initRunState(a *loopArgs, sess *session.Session) {
	if sess == nil {
		a.state = make(map[string]json.RawMessage)
	} else {
		a.state = cloneSessionState(sess.State)
	}
	a.stateSet = make(map[string]json.RawMessage)
	a.stateDel = make(map[string]struct{})
}

func (r *Runner) agentName() string {
	return strings.TrimSpace(r.agent.Name())
}

func (r *Runner) setStateKey(a *loopArgs, key string, value any) {
	if a.state == nil {
		a.state = make(map[string]json.RawMessage)
	}
	if a.stateSet == nil {
		a.stateSet = make(map[string]json.RawMessage)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return
	}
	cp := make(json.RawMessage, len(raw))
	copy(cp, raw)
	a.state[key] = cp
	a.stateSet[key] = raw
	delete(a.stateDel, key)
}

func (r *Runner) deleteStateKey(a *loopArgs, key string) {
	if a.state == nil {
		a.state = make(map[string]json.RawMessage)
	}
	if a.stateSet == nil {
		a.stateSet = make(map[string]json.RawMessage)
	}
	if a.stateDel == nil {
		a.stateDel = make(map[string]struct{})
	}
	if _, ok := a.state[key]; !ok {
		if _, pending := a.stateSet[key]; !pending {
			return
		}
	}
	delete(a.state, key)
	delete(a.stateSet, key)
	a.stateDel[key] = struct{}{}
}

// persistState 只回写本次运行修改过的状态键，保留其他并发写入的状态与消息。
func (r *Runner) persistState(ctx context.Context, a *loopArgs) error {
	if a == nil || (len(a.stateSet) == 0 && len(a.stateDel) == 0) {
		return nil
	}
	sess, err := r.sessions.GetOrCreate(ctx, a.key)
	if err != nil {
		return err
	}
	if sess.State == nil {
		sess.State = make(map[string]json.RawMessage)
	}
	for key := range a.stateDel {
		delete(sess.State, key)
	}
	for key, raw := range a.stateSet {
		sess.State[key] = raw
	}
	if err := r.sessions.Save(ctx, sess); err != nil {
		return err
	}
	a.stateSet = make(map[string]json.RawMessage)
	a.stateDel = make(map[string]struct{})
	return nil
}

func (r *Runner) clearAgentSkillState(a *loopArgs) {
	if a == nil || len(a.state) == 0 {
		return
	}
	loadedPrefix := skill.LoadedPrefix(r.agentName())
	docsPrefix := skill.DocsPrefix(r.agentName())
	for key := range a.state {
		if strings.HasPrefix(key, loadedPrefix) || strings.HasPrefix(key, docsPrefix) {
			r.deleteStateKey(a, key)
		}
	}
}

func (r *Runner) setLoadedSkill(a *loopArgs, name string, docs []string) {
	now := time.Now().UTC()
	if !now.After(a.lastSkillLoad) {
		now = a.lastSkillLoad.Add(time.Nanosecond)
	}
	a.lastSkillLoad = now
	r.setStateKey(a, skill.LoadedKey(r.agentName(), name), now.Format(time.RFC3339Nano))
	if len(docs) > 0 {
		r.setStateKey(a, skill.DocsKey(r.agentName(), name), docs)
	} else {
		r.deleteStateKey(a, skill.DocsKey(r.agentName(), name))
	}
}

func (r *Runner) capLoadedSkills(a *loopArgs) {
	if r.skills == nil || a == nil || a.state == nil || r.skillOpts.maxLoaded <= 0 {
		return
	}
	entries := skill.ReadLoadedState(a.state, r.agentName())
	if len(entries) <= r.skillOpts.maxLoaded {
		return
	}
	for _, entry := range entries[r.skillOpts.maxLoaded:] {
		r.deleteStateKey(a, skill.LoadedKey(r.agentName(), entry.Name))
		r.deleteStateKey(a, skill.DocsKey(r.agentName(), entry.Name))
	}
}

func (r *Runner) consumeLoadedSkillsOnce(a *loopArgs) {
	if r.skills == nil || a == nil || a.state == nil || r.skillOpts.loadMode != skill.LoadModeOnce {
		return
	}
	entries := skill.ReadLoadedState(a.state, r.agentName())
	for _, entry := range entries {
		r.deleteStateKey(a, skill.LoadedKey(r.agentName(), entry.Name))
		r.deleteStateKey(a, skill.DocsKey(r.agentName(), entry.Name))
	}
}

// prepareSkillsForRun 校验并应用预加载技能，同时处理 turn 模式的跨运行清理。
func (r *Runner) prepareSkillsForRun(ctx context.Context, a *loopArgs, loads []skill.LoadRequest) error {
	if r.skills == nil {
		if len(loads) > 0 {
			return fmt.Errorf("%w: 未配置技能库，无法预加载技能", ErrInvalidRequest)
		}
		return nil
	}
	type resolvedLoad struct {
		name string
		docs []string
	}
	resolved := make([]resolvedLoad, 0, len(loads))
	if len(loads) > 0 {
		if r.skillOpts.maxLoaded > 0 && len(loads) > r.skillOpts.maxLoaded {
			return fmt.Errorf("%w: 预加载技能数量 %d 超过上限 %d", ErrInvalidRequest, len(loads), r.skillOpts.maxLoaded)
		}
		seen := make(map[string]struct{}, len(loads))
		for _, load := range loads {
			name := strings.TrimSpace(load.Name)
			if name == "" {
				return fmt.Errorf("%w: 预加载技能名称不能为空", ErrInvalidRequest)
			}
			if _, ok := seen[name]; ok {
				return fmt.Errorf("%w: 重复预加载技能 %q", ErrInvalidRequest, name)
			}
			seen[name] = struct{}{}
			sk, err := r.skills.Get(ctx, name)
			if err != nil {
				return fmt.Errorf("%w: 预加载技能 %q 失败: %v", ErrInvalidRequest, name, err)
			}
			_, docNames, err := skill.SelectDocs(sk, load.Docs, load.IncludeAllDocs)
			if err != nil {
				return fmt.Errorf("%w: 预加载技能 %q 文档失败: %v", ErrInvalidRequest, name, err)
			}
			resolved = append(resolved, resolvedLoad{name: sk.Name, docs: docNames})
		}
	}
	if r.skillOpts.loadMode == skill.LoadModeTurn {
		r.clearAgentSkillState(a)
	}
	for _, rl := range resolved {
		r.setLoadedSkill(a, rl.name, rl.docs)
	}
	r.capLoadedSkills(a)
	return nil
}

func (r *Runner) buildSystemPrompt(ctx context.Context, a *loopArgs) (string, error) {
	key := a.key
	parts := make([]string, 0, 4)
	if inst := strings.TrimSpace(r.agent.Instruction()); inst != "" {
		parts = append(parts, inst)
	}
	if r.skills != nil {
		if metas, err := r.skills.List(ctx); err == nil {
			overview := skill.BuildOverview(metas, skill.OverviewOptions{
				Max:   r.skillOpts.maxOverview,
				Query: latestUserQuery(a.messages),
			})
			if overview != "" {
				parts = append(parts, overview)
			}
		}
		r.capLoadedSkills(a)
		entries := skill.ReadLoadedState(a.state, r.agentName())
		if len(entries) > 0 {
			sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
			agentName := r.agentName()
			blocks := make([]string, 0, len(entries))
			for _, entry := range entries {
				sk, err := r.skills.Get(ctx, entry.Name)
				if err != nil {
					continue
				}
				docNames := skill.ReadDocsState(a.state, agentName, entry.Name)
				docs, _, err := skill.SelectDocs(sk, docNames, false)
				if err != nil {
					docs = nil
				}
				if r.skillOpts.loadedInToolResults && historyContainsMarker(a.messages, skill.LoadedMarker(entry.Name)) {
					continue
				}
				blocks = append(blocks, skill.FormatLoaded(sk, docs))
			}
			if len(blocks) > 0 {
				if r.skillOpts.loadedInToolResults {
					parts = append(parts, "已加载技能上下文：\n\n"+strings.Join(blocks, "\n"))
				} else {
					parts = append(parts, strings.Join(blocks, "\n"))
				}
			}
		}
	}
	if r.memories != nil && r.cfg.PreloadMemory > 0 {
		items, err := r.memories.Preload(ctx, memory.Key{AppName: key.AppName, UserID: key.UserID}, r.cfg.PreloadMemory)
		if err == nil && len(items) > 0 {
			var sb strings.Builder
			sb.WriteString("已知的用户长期记忆：")
			for _, item := range items {
				sb.WriteString("\n- ")
				sb.WriteString(item.Content)
			}
			parts = append(parts, sb.String())
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

func latestUserQuery(msgs []schema.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == schema.RoleUser {
			return msgs[i].Content
		}
	}
	return ""
}

func historyContainsMarker(msgs []schema.Message, marker string) bool {
	for i := range msgs {
		if msgs[i].Role == schema.RoleTool && strings.Contains(msgs[i].Content, marker) {
			return true
		}
	}
	return false
}
