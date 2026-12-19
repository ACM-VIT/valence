# Writing Valence GitHub issues

1. Use [ACM-VIT/valence](https://github.com/ACM-VIT/valence) unless the user names another repository. Check its default branch for the behavior and search [issues](https://github.com/ACM-VIT/valence/issues) and [pull requests](https://github.com/ACM-VIT/valence/pulls), including closed issues and merged PRs, before drafting. If the same work already has an issue, link it. A closed issue can still describe unfinished work, so check its closure reason and the current code before suggesting a follow-up or reopening it.
2. Give the issue one deliverable with a short, imperative title in the form `<type>(<area>): <action>`. Use `feat` for a feature and `fix` for a bug. The scope describes the work and can be more specific than the label. For example, `feat(problems): add sample problems` uses `backend`, and `feat(judge): language registry` uses `judge`. [Problem issue #13](https://github.com/ACM-VIT/valence/issues/13) · [Judge issue #15](https://github.com/ACM-VIT/valence/issues/15)
3. Use the body below. In **What**, describe the expected behavior. For a bug, include the current behavior, how to reproduce it, and relevant environment details when known. In **Why**, explain who needs the change or what work it unblocks. In **Tasks**, list the implementation work. In **Acceptance criteria**, spell out observable outcomes or checks. Link the smallest relevant set of files, docs, and dependencies. The judge issues show how to express real prerequisites. [Isolate wrapper #14](https://github.com/ACM-VIT/valence/issues/14) · [Compile step #16](https://github.com/ACM-VIT/valence/issues/16)
4. Use the existing label for the primary area. The current labels are `ui` for the web app, `backend` for the Go API and application data, `judge` for the worker and problem evaluation, and `infra` for development tooling, CI, deployment, and operations. Verify the available labels in the target repo when filing. [Repository labels](https://github.com/ACM-VIT/valence/labels)
5. For a known spec task, keep its existing `<!-- valence-task: V-### -->` marker at the top of the body. Leave the marker out when there is no confirmed spec ID.

## Issue body

```markdown
**What**
Describe the change in one or two sentences.

**Why**
Explain the user need or dependency.

**Tasks**
- [ ] Describe a concrete piece of work.

**Acceptance criteria**
- [ ] Describe an outcome a reviewer can verify.

Depends on #123.
```

Include the dependency line only when the issue has a real prerequisite. A draft stays in chat or a local file. When the user explicitly asks to file the issue, create it with the title, body, and appropriate label, then return the GitHub link.
