# A door visit's category gets a second opinion

- **Date:** 2026-12-08, chosen while fixing the door prompt against the household's model
  (qwen3.5-9b) before the first real door conversation.

Against the real model, the door's conversation sometimes said the right words without the
tokens: it spoke the 911 line to a scripted accident but wrote no `[CATEGORY: emergency]` and
no `[MESSAGE: …]`, so the card would have read "other". The choices:

1. **The summary model names the visit too.** The visit's summary request (already made at the
   end of every visit) also returns `category`. The conversation's category stands; the summary
   model's fills in when the conversation named none, before falling back to `other` (D13).
2. **An emergency from either wins.** Missing a real emergency is worse than an emergency card
   for a visit that was not one.
3. **An emergency reply ends the visit,** with the 911 line and no goodbye: the household is told
   when the visit ends. Telling them during the visit is a follow-up.
4. **A reply that asks anything never ends the visit**, for the door and the phone receptionist
   alike: before, only a reply ending in a question mark was caught, and "What should I tell
   them? Goodbye! [END]" lost a neighbour's message.
