# At night a face is named only at 0.50 or more

- **Date:** 2026-12-09, decided by the user ("a bad recognition is dangerous here").
  Tightens [2026-12-07-light-aware-faces](2026-12-07-light-aware-faces.md).

At 17:16 another household member, not enrolled, walking up at night, matched the user at
0.43 on their first three frames. The user has several night faces enrolled, so the old rule
(0.363 and an 0.08 lead) named the user: the session greeted them by name, unmuted the outdoor
chime and would not have screened the press. Over the whole visit the visitor scored 0.26.
The user scored 0.55 and 0.56 that evening.

**Superseded** by [2026-12-10-one-naming-floor](2026-12-10-one-naming-floor.md): the floor now applies by day too.

**Decision:** at night, a member or guest is named only at `thinFloor` (0.50) or more, however
many night faces they have; by day the rule is unchanged. A person below it is unsure: they get
the nameless greeting and their press is screened, which is the safe mistake.
