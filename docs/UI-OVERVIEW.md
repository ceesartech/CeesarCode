# User interface

## Home page

1. **Start an interview** opens track selection. **Create session** uses built-in questions unless you select a question pool. Pairing and provider configuration are under optional setup. The timer starts when you select **Start Round**.
2. **Browse practice problems** opens the **Practice Library** without an API key. Search by title, filter by **Coding** or **System Design**, and sort alphabetically. **Browse problems** returns to the same library filters.
3. **Open an existing interview** opens the session ID form. Use **Copy Session ID** in the interview header before leaving an active round. Leaving does not pause the server clock.

The home links use `#interview`, `#practice`, and `#resume-interview`. Existing `#problem=<id>` bookmarks still open the practice editor. These links do not contain provider keys or session IDs.

## Practice workspace

- Coding problems open the Monaco editor and problem statement. On desktop, **Show problem list** opens the optional switcher. On narrow layouts the statement moves above the workspace.
- **Program input (stdin)** accepts custom text, including blank input and whitespace. **Mean of N Floats** also includes a sample. Switching back to **Custom** restores your text.
- **Run** uses that input and shows standard output and standard error separately. **Submit** grades against the problem's tests and displays a separate verdict. Code or language edits mark both results stale; input edits mark only Run results stale.
- System design problems open an Excalidraw canvas rather than a graded editor. **Notebook** is a separate Python scratchpad for eligible coding problems, not the Run or Submit environment.
- Drafts are excluded from the learner catalog. An existing bookmark can still open a draft for inspection, without Run or Submit. **Authoring tools** exposes creation and the legacy generator. **Manage problems** reveals drafts and cleanup controls for authorized interviewers or an unpaired local practice server.

## Interview rounds and reports

**Run** saves and executes a current coding draft with the selected input without grading it. If you change the code, language, or input, old output is marked stale. **Save Draft** saves without running. **Finish** confirms and freezes the artifact for review or grading. When time expires first, the server freezes the last saved draft.

Automated grading, AI interviewer feedback, and human interviewer ratings are separate. A sandbox launch failure does not produce a candidate verdict or grade. Candidates see round scores only after publication, without reviewer notes or private cases.

See [local interview setup](LOCAL_INTERVIEW_SETUP.md) for browser pairing, provider keys, and the verified coding pilot or [local practice setup](LOCAL_PRACTICE_SETUP.md) for the keyless flow.
