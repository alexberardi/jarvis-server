# Chat replies are sent without the word pause

- **Date:** 2026-12-31 (user: "make the improvements necessary" to get turns well under 5 s on a
  cloud model, including changing how replies are produced)

Typed chat (`POST /mobile/chat`, the web chat) still sends a finished answer as one `delta` per
word, but no longer sleeps 20 ms after each. Supersedes the pause in D32
([../cc/QUESTIONS.md](../cc/QUESTIONS.md)); the word framing is unchanged, so clients need no
update. On Claude Sonnet 5.5 the pause was 0.3-0.8 s of every tool turn (phone chat median
3.56 s to 2.89 s).

Streaming the model's text as it is written was tried and dropped. After a tool result, Sonnet
5.5 sends its whole reply in one burst at the end of the call (first token within a few ms of the
last), so streaming gained nothing on time to first text. And text streamed before the tool
loop's guards run can be wrong: a success claim over a failed tool that the failed-claim retry
then replaces, narration a re-asked step repeats. The client sees text only after the guards.
