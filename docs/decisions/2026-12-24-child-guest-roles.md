# Child and Guest roles (N10)

- **Date:** 2026-12-24, user (answers on loop item #78)

N10's Child and Guest ([SIMPLE-SETUP](../SIMPLE-SETUP.md)) are household roles that rank below
member: `guest < child < member < power_user < admin`. Every check that asks for member or
higher refuses them, so a route has to name `child` to let a child in. Refusing by default is
the safe side of a security boundary.

- **Child:** keeps their own profile (their name, their own voice profile); no household
  settings, no purchase approvals, nothing else a member reaches until a route names them.
  "No adult content" is a line in the system prompt plus the music providers' own explicit
  filters; hiding store add-ons marked adult waits until add-ons carry such a flag.
- **Guest:** a membership with an end date (`expires_at`, required) and a list of scopes, the
  capability tags the inviter picks (`lights`, `music`, ...). A tool runs for a guest only when
  its tag is in the list; untagged tools are refused. After the end date the membership grants
  nothing, and a user whose every membership is an ended guest one is refused at sign-in and on
  every token (401). Invite codes can make a child but not a guest (a guest needs the date).

The work was split: the role model and the tier tests first (#78), then guest scope
enforcement, the child content limits, and the People page on web and phone.
