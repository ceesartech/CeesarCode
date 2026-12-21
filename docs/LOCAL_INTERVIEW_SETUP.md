# Local Docker interview setup

Use `just start` for grading and browser-entered keys in the same stack. It needs [Just](https://github.com/casey/just), Docker with job-scoped volume mounts, and OpenSSL on the host. For solo practice and grading without certificate or key setup, use `just start-practice`. Both commands use the same Compose project and interview data.

1. Run `just start`. The command prints `https://127.0.0.1:8443` and the public certificate authority (CA) file, normally `~/.config/ceesarcode/local-tls/ca.crt`.
2. Trust that public CA explicitly for your local browser or use your operating system's trust UI. Confirm the file is the one generated on this machine. Do not bypass certificate warnings or distribute private key files. The app checks its own HTTPS health using the public CA; it does not install trust on your host.
3. Open **https://127.0.0.1:8443** and select **Start an interview**, then expand **Optional: Pairing, Question Pools, and AI Setup**. In a local terminal, run `just setup-code`. Copy the code into **Setup code**, then select **Pair browser**. It expires after five minutes and works once. Run the command again if it expires, is lost, or is rejected after repeated attempts.
4. Choose your provider and model in **Question Pool**. Paste the provider key into **Provider API key**. It stays in memory and follows the [temporary key lifetime](BACKEND_API.md#llm-providers). Use **Sign out** to unpair; the app also unpairs on restart.

For **Researched Coding Draft**, configure `TAVILY_API_KEY` through the host environment used to start Compose, using your secret manager or shell credential-loading workflow. Do not pass the secret as a recipe argument, put it in repository files, or paste it into the provider-key field. Run `just start` again after changing the search configuration. Search and LLM usage are billed separately; ordinary pools and grading do not require Tavily.

For modeling rounds, run `just sandbox-ml` once before starting an ML modeling session. The scientific Python image is larger than the standard language image and is not built automatically.

## Try the verified coding pilot

The **Verified coding pilot** section is at the bottom of **Question Pool** on the new interview screen. When generation is unavailable, it tells you what to do next. If the section itself is missing after reloading, rebuild the app from this checkout.

The local-only pilot is off after a plain `just start`. When no interview is in progress, run the command for the track you want to test, then reload **https://127.0.0.1:8443**. If pairing was cleared by the restart, run `just setup-code` and select **Pair browser**. No Tavily key or special model is needed.

| Track | Local opt-in command | Generated question |
| --- | --- | --- |
| Software Engineering | `CQ_VERIFIED_CODING_PILOT=1 just start` | Count contiguous runs that meet a threshold |
| ML Engineering | `CQ_VERIFIED_CODING_PILOT_MLE=1 just start` | Choose the threshold that maximizes F1 |
| Quant Research | `CQ_VERIFIED_CODING_PILOT_QUANT_RESEARCH=1 just start` | Compute rolling scaled population variance |

1. Select the enabled track, fill in Company, Role, and Level under **Question Pool**, and use your existing provider and model. Choose **Generate verified coding pilot**. An invalid or weak test proposal is rejected and not saved.
2. Create a session with the selected pilot pool, then start the track's round: **Unaided Coding**, **Unaided ML Coding**, or **Unaided Numerical Coding**. Choose an example under **Program input (stdin) for Run**, click **Load sample input**, then click **Run**. Compare the program's stdout with the selected sample's expected output. You can also type your own input. **Finish** uses the pinned private tests, not the input box. Sessions created before the sample control was added still support pasting input from the statement.
3. Finish the round with a correct solution. In a second session with the **same pool**, finish with a representative wrong solution. For Software Engineering, count every qualifying element instead of each run. For ML Engineering, break equally good F1 ties toward the lower threshold instead of the higher one. For Quant Research, use cumulative sums without removing the tick that leaves the window. The first solution should be accepted and the second should fail at least one test. Check that an unpaired browser opening either session sees aggregate results, not the private cases.
4. To disable new pilot questions for a track, set its flag to `0` (or unset it) and rerun `just start`. Previously started sessions retain their tests. Do not delete pinned bundles or switch to a build that cannot read them.

## Troubleshooting

If a coding round displays a grading error instead of a verdict, it is unscored. Check `just logs` for sandbox lifecycle errors and see [sandbox verification](SANDBOX.md#verifying-it). Do not treat it as a wrong answer or ask the candidate to change their code based on it.

If **Setup code** is missing after you expand optional setup, check the URL. The HTTP practice stack at port 8080 has no pairing UI. Use `just logs` to diagnose startup or certificate failures. `just stop` stops either mode without deleting interview data. To switch to [keyless HTTP practice](LOCAL_PRACTICE_SETUP.md), run `just start-practice` after any active interview is finished. `just start-local-https` is the same as `just start`. If you retire the HTTPS setup, remove trust for its CA from the browser or operating-system trust store.
