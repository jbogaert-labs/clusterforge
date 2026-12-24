# A weekly drill of the alert chain

Between a problem and the person who has to hear of it stands a chain: the alert action that takes the problem, the channel, the token of that channel, the phone and its subscription. Every part can stop working without a sign: a token expires, a phone loses its subscription, an alert action no longer matches after a change. You notice on the day it matters.

The *Test alarm* of an alert action shows that a channel accepts a message at the moment you press the button. It does not show that the channel still does next month, that a real problem takes the same way, or that someone sees the message.

With the plugin *Weekly drill of the alert chain* on, ClusterForge opens a drill problem at a set moment every week. It goes the way a real problem goes, and someone has to acknowledge it. The plugin is experimental and off until you turn it on under *Settings → Plugins*. It needs the monitoring plugin.

## How a drill goes

1. At the weekly moment ClusterForge opens the problem *Drill of the alert chain: acknowledge this alert* under *Monitoring → Problems*. It is about ClusterForge itself and has the severity you chose. Nothing is broken, and the alert says so.
2. The problem goes through your alert actions like a real problem of that severity: the first step at once, the later steps and the reminders for as long as nobody acknowledges it. The drill sends nothing itself, which is the point of it.
3. Someone acknowledges the problem, in the list or with the button in the notification (plugin [Buttons in the notification](monitoring-buttons.md)). The drill ends at once and the problem closes.
4. When nobody acknowledges it within the wait, the drill ends as not acknowledged, and the problem *Alert chain not proven: the last drill was not acknowledged* stays in the list until a later drill is acknowledged.

The drill counts as no downtime of anything: it is not in the availability of a service.

## Which alert actions take the drill

The same ones that take a real problem of that severity about ClusterForge itself:

- An action takes the drill when its lowest severity is at or below that of the drill and its condition on the name, if it has one, matches. The name condition sees the name as it is kept: `Oefening van de meldketen: bevestig deze melding`.
- An action that is limited to clusters, hosts or tags does not take it: the drill has none of them.
- Without any alert action a problem goes to every channel, and so does the drill.

The card names the alert actions that take the drill, and warns when none does: the drill would then reach nobody. Choose the severity whose way you want to prove. To prove a second channel, give an alert action a later step with that channel: the drill reaches it when the first one stays unanswered.

The notifications treat the alerts of the drill like those of a real problem of that severity. Quiet hours, mutes and the hourly limit apply in the same way, and the card says so when they kept an alert back.

## Acknowledging

Acknowledge the problem under *Monitoring → Problems*, or press *Acknowledge* in the notification. Closing the problem by hand acknowledges it too.

- The drill ends the moment it is acknowledged. The message that the problem is over says who acknowledged the drill and after how many minutes. It goes to the channels that heard of the drill, from the alert actions with *Send a message when the problem is resolved* on. An action with *Send a message saying who acknowledged the problem* on sends that message as well, as it does for any problem.
- *Quiet for 1 hour* is no acknowledgement. The reminders wait, the drill keeps waiting, and its wait keeps counting.

## A drill that nobody acknowledges

When the wait is over, the drill problem closes. The message that it is over says that nobody acknowledged the drill and that the alert chain is not proven.

The problem *Alert chain not proven: the last drill was not acknowledged* then stands in the list, with severity warning and the moment of the drill. It sends no alert of its own: the drill sent its alerts already, and an alert that nobody saw is not helped by one more. It ends when a later drill is acknowledged, a weekly one or one by hand. You can close it by hand.

*Monitoring → Alert actions* shows what was sent for the missed drill, which is where to start looking.

## The card under Alert actions

With the plugin on, *Monitoring → Alert actions* shows a card for administrators.

- **Set up** chooses the day of the week, the time, the time zone, the severity and the wait.
- **Drill now** starts a drill by hand, next to the weekly ones: to try the chain after you changed a channel or an alert action. It counts like a weekly drill.
- The card says when the next drill is, and which alert actions take it.
- The last twelve drills, each with:

| Column | What it shows |
| --- | --- |
| *When* | The start of the drill, and whether it was the weekly one or one by hand |
| *Outcome* | *waits for acknowledgement*, *acknowledged* with who did and how fast, *not acknowledged*, or *stopped* |
| *Step* | The highest step of an alert action that was sent |
| *Delivered* | The channels the notifications sent the alerts of the drill to: green when every alert was delivered, amber when some failed, red when none arrived. Hover for the numbers. Next to them why the notifications kept an alert back: bundled, a repeat, muted, over the limit, or quiet hours |

What was delivered is shown for as long as the notifications keep their log, which is 30 days.

## The settings

| Setting | Default | Meaning |
| --- | --- | --- |
| Day and time | Monday 09:00 | The weekly moment |
| Time zone | that of the server | The time zone of the day and the time, such as `Europe/Brussels`. The time stays the same on the clock across a change to or from summer time |
| Severity | high | Warning, average, high or disaster. The alert actions treat the drill as a real problem of this severity. Below warning a problem is only listed, so there is nothing to practise |
| Wait | 240 minutes | How long the drill waits for an acknowledgement, from 15 minutes to 24 hours |

## When a drill starts

- **At the weekly moment**, within a minute.
- **The weekly moments count from when you turn the plugin on or save the settings.** A moment that had passed by then starts no drill: saving at ten what was set for nine starts nothing until next week.
- **When ClusterForge was down at the moment**, the drill starts when it is back, up to three hours late. Later than that it waits for next week, so no drill comes at a moment nobody expects it.
- **One drill at a time.** *Drill now* is refused while a drill waits for its acknowledgement, and a weekly moment that falls in a running drill starts its drill when that one has ended, within the same three hours.

## Turning the plugin off

A drill that runs ends without a message and shows as *stopped*. The problem *Alert chain not proven* closes. The history of the drills and the settings stay. When you turn the plugin on again, the weekly moments count from then.

## API

For administrators, under `/api/v1`:

| Call | What it does |
| --- | --- |
| `GET /monitor/drill` | The settings, the next moment, the alert actions that take the drill and the last twelve drills |
| `PUT /monitor/drill` | Saves the settings: `weekday` (0 is Sunday), `time` (`hh:mm`), `timezone`, `severity` (2 to 5) and `wait_minutes` (15 to 1440) |
| `POST /monitor/drill/start` | Starts a drill by hand |

## In the event log

The event log gets a line when the settings are saved, when a drill starts and when it ends: *Monitoring: drill of the alert chain set up*, *Monitoring: drill of the alert chain started* and *Monitoring: drill of the alert chain ended*. The line of the end says who acknowledged the drill and after how many minutes, or that nobody did.
