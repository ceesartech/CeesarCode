# AI question generation

There are separate workflows for interviews and practice authoring. None is required to Run or Submit an existing coding problem.

| Workflow | Where to find it | What it saves or grades |
| --- | --- | --- |
| **Question Pool** | **Start an interview**, under optional setup | Generates pool items that can be selected when creating a session. Ordinary generated coding items do not become trusted test suites. |
| **Verified coding pilot** | Bottom of **Question Pool** | A track opt-in for one reviewed problem family. The server checks proposed cases with a deterministic oracle, pins the suite, and grades without an LLM call. |
| **Researched Coding Draft** | Interview setup | Tavily retrieves public sources and the selected model writes a preview. It is neither saved to a pool nor scored. |
| **Legacy practice generator** | **Authoring tools** in the practice interface | Saves authored practice material. An unverified draft is not available for Run or Submit from the learner library. |

To configure the interview provider and model, use [local interview setup](LOCAL_INTERVIEW_SETUP.md). The paired browser can supply a temporary key. Web search for the researched preview uses the server's Tavily configuration, separate from the model key. See the [provider contract](BACKEND_API.md#llm-providers) and [preview API](BACKEND_API.md#researched-coding-draft-preview).

The legacy practice generator is distinct from interview pools. Its existing API uses server-side provider configuration; it does not use the interview browser's temporary credential. Review generated material before making it available in practice.
