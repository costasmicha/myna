# myna

## 0.2.0

### Minor Changes

- [#1](https://github.com/costasmicha/myna/pull/1) Thanks [@apoeco](https://github.com/apoeco)! - Add the opt-in `pr-items = period` client setting, so a PR gets one item per billing period instead of one per day. `suggest` rewords the earlier item when the PR merges instead of drafting a second one, `add` points more work on the PR at that item unless it is tagged `followup`, and `check` warns about repeats already in the log. The default stays `day`.
- [#1](https://github.com/costasmicha/myna/pull/1) Thanks [@apoeco](https://github.com/apoeco)! - Add `amend --move`, `amend --clear` and `hours --flat`, which work with either setting.

## 0.1.0

- Initial release: a work log your coding agent keeps, for invoices, weekly updates and brag docs.
