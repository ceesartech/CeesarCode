# Make the home page interview-first

Status: implemented; browser walkthrough pending

## Problem

The current home opens the coding judge with an empty editor area and promotes a legacy AI generator. Interview practice, the established question pool workflow, and the way to reopen an existing session are less visible.

## Requirements

1. Open a focused home page at the app root. Make **Start an interview** primary, **Browse practice problems** the no-key option, and **Open an existing interview** a direct path to the session ID form. Show Machine Learning Engineering, Quant Development, Quant Research, and Software Engineering.
2. Keep the original practice workspace and project data. Preserve direct `#problem=` links and support browser Back and Forward between home, practice, a problem, and interview setup. Provide a visible way back home.
3. Keep question-pool generation in Interview Mode. Move the older generator and Create Problem behind a secondary authoring control in the practice workspace. Do not log credential fragments or legacy generator request data in the browser.
4. Keep the home layout usable on narrow screens and in both existing color modes. Use semantic controls and visible keyboard focus.

## Non-goals

Do not change the original editor, grading, interviewer pairing, provider keys, or Tavily. Do not add a framework, change session storage, or redesign the interview itself.

## Acceptance checks

- [x] `home-navigation.test.mjs` covers the home actions, four role tracks, both theme toggle labels, valid and malformed routes, and legacy problem links. These six tests and the production build passed in `make verify`.
- [ ] In the browser, the three home actions reach their intended views. The resume action goes straight to the existing session ID form. Browser Back and Forward preserve navigation, and `#problem=` links still open the original editor.
- [ ] At a narrow viewport and in both themes, each home action is easy to read and reach with the keyboard. The practice workspace still supports the same editor, problem bank, and authoring tools.
- [x] `make verify` passed (exit 0).

## Rollback

Revert the frontend navigation and home component. No server configuration, interview data, or problem identifiers change.
