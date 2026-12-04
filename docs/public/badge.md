# Using the badge

The badge app has a page for each waiting question, a **Now** page with your agents and pull requests, and a
**Desk** page. Five buttons do everything, and the four case lights tell you when something needs you.

<!-- toc -->

## In plain words

- **Left and Right** move between pages. **Up and Down** choose. **Select** sends or opens.
- **A new question takes over the screen.** Pick an answer and press Select; "Answer sent" confirms it.
- **On Now,** select an agent or pull request to read its status and to snooze, dismiss or mute it.
- **Face down** means do not disturb: the screen dims and the buttons rest until you turn it back.

## The pages

Marks at the bottom right show where you are; maple marks are questions.

<figure>
<img src="../../app/site/img/docs/badge-now-light.png" alt="The Now page: one question waiting, a tally of 2 needing you, 1 working and 2 done, and a list with claude and the pull request web#412 needing you, copilot working, codex and rex-deploy done" width="640" height="480">
<figcaption><b>Now</b>: who needs you comes first. The PR tag marks a pull request.</figcaption>
</figure>

| Page | Shows | Buttons |
| --- | --- | --- |
| Question (one per waiting question) | Who is asking, the time left, the question and up to six choices. The line under the header drains as time runs out and turns red in the last fifth. | Up/Down choose, Select send |
| Now | A headline (questions waiting, items needing you, or how many are working), a tally by state, and up to eight agents and pull requests, five at a time | Up/Down pick, Select opens the item |
| Desk | Battery, room light, backlight, tilt, face-down and free memory | |

Items on **Now** are sorted: needs you first, then working, then done. Pull requests carry a **PR** tag.

## Answering a question

<figure>
<img src="../../app/site/img/docs/badge-question-light.png" alt="A question from claude with 85 seconds left: which migration strategy to use for the orders table, with four choices, the first highlighted" width="640" height="480">
<figcaption>A question takes over the screen. The line under the header drains as its time runs out.</figcaption>
</figure>

1. Press **Up** or **Down** to choose.
2. Press **Select**. The badge shows "Answer sent" and the case lights flash twice.

<figure>
<img src="../../app/site/img/docs/badge-sent-light.png" alt="The badge after an answer: a green Answer sent notice at the bottom, and copilot's question next" width="640" height="480">
<figcaption>“Answer sent”, and the next waiting question comes up.</figcaption>
</figure>

The companion checks every answer against the question's id, version and session before passing it on. If the
question changed, expired or was answered at the computer while you were choosing, the badge says so ("Not sent:
question expired") and nothing reaches the agent.

Every question that comes from a harness hook has **Answer at the computer**: choose it and the agent asks in the
terminal instead.

## Acting on an agent or pull request

On **Now**, pick an item and press **Select** to see its status text, where it came from (Herdr, Rex, GitHub or an
agent) and how long it has been in that state. Then:

<figure>
<img src="../../app/site/img/docs/badge-detail-light.png" alt="The detail of pull request web#412: needs you, a review for you to move the session cache to Redis, and the actions Open on computer, Snooze 1 hour, Dismiss until it changes, Mute repo web and Back" width="640" height="480">
<figcaption>A pull request, with its actions.</figcaption>
</figure>

| Action | What it does |
| --- | --- |
| Open on computer | Opens the item's link (a pull request, say) in your computer's browser |
| Snooze 1 hour | Hides it for an hour |
| Dismiss until it changes | Hides it until its state or text changes |
| Mute | Hides everything from that agent, or that repository's pull requests, until you unmute |

Snoozes, dismissals and mutes survive restarts. When anything is hidden, the last row on **Now** reads "N hidden";
select it to unmute or to bring back everything you snoozed or dismissed. The setup page's Overview offers the same
actions.

## Toasts

A short notice rises from the bottom edge when something changes: "claude needs you", "copilot finished",
"web#412 ready to merge". Needing you beats finishing, and several at once become a count. Nothing is announced
while the badge is face down or just after you act.

## Case lights

The four white case lights, highest priority first:

| Pattern | Means |
| --- | --- |
| Two quick flashes | Your answer was accepted |
| Slow pulse, all four | A question is waiting |
| Fast blink | A question is in the last fifth of its time |
| One light, a short blink every 1.5 s | The badge lost the companion |
| A light chasing around | An agent is blocked, with no question |
| One pass across | An agent finished, or a pull request went green |

Choose **all**, **questions only** or **off** under **Agents** on the setup page (`lights`). The lights also dim in a
dark room.

## Desk sensing

- **Face down** for a second: do not disturb. The screen shows a moon and how many questions wait, the backlight goes
  to minimum and the buttons are ignored. Turn it face up to resume ("Welcome back"). The case lights keep signalling
  unless you turn off `dnd_lights`.
- **Room light** sets the backlight, from 30% of your menu level in a dark room to full in a bright one. Leaving the
  app restores your level.

## The header

The header shows the battery and how the badge is connected: **USB**, **Wi-Fi** or **BT**. "offline" means it has not
heard from the companion for 8 seconds; "not paired" means it has never been paired for wireless use.

## Try it without a badge

[The live demo](../../app/site/try/index.html) runs this app in your browser with a pretend companion, so you can try every
button.
