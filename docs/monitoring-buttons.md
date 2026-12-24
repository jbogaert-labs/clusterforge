# Buttons in the notification

A notification of the monitoring on ntfy can carry buttons, so you deal with a problem from your phone without opening ClusterForge and signing in.

The plugin *Buttons in the notification* is experimental and off until you turn it on under *Settings → Plugins*. It needs the monitoring plugin.

## The buttons

| Button | What it does |
| --- | --- |
| *Acknowledge* | Acknowledges the problem, as *Acknowledge* under *Monitoring → Problems* does. The reminders stop, and the channels that heard of the problem are told when the alert action says so. It does not close the problem |
| *Quiet for 1 hour* | No step and no reminder of an alert action goes out for this problem for an hour. It is no acknowledgement: when the hour is over and the problem is still open, the reminders go on, starting with a step that came due meanwhile. The message that the problem is over still comes |
| *Remedy* | Starts the remedy of the problem, the command you linked to its trigger under *Monitoring → Remediation*. Only shown for a remedy where you allowed it |

The texts on the buttons are in the language of the server. The first two remove the notification from the phone once ClusterForge answered; the remedy leaves it, so you see the message that the problem is over.

*Quiet for 1 hour* is about this one problem. A problem that is resolved and comes back within the hour is a new problem and alerts again. For a trigger that keeps going on and off, mute it under *Monitoring → Problems*.

## Which notifications get them

| Notification | Buttons |
| --- | --- |
| The first alert of a problem of the monitoring, and every later step and reminder | Yes |
| One alert for the same problem on several hosts | No: it is about several problems |
| Acknowledged, resolved | No |
| An alert of ClusterForge itself: a service that is down, split-brain, a disk fault | With the plugin [One list of problems](monitoring-one-list.md) on: *Acknowledge* and *Quiet for 1 hour*. Without it such an alert is no problem in the list, so there is nothing to acknowledge |
| A test message, an overview, a report | No |
| A channel of another kind: Telegram, Slack, mail, a webhook | No: only ntfy shows buttons |

## What you need

1. A channel of the kind ntfy under *Settings → Notifications*.
2. The *Address of ClusterForge* on that page: the address at which your phone reaches ClusterForge, such as `https://cf.example.com`. Without an address there are no buttons.
3. The plugin turned on.
4. For *Remedy*: the box *May be started with the Remedy button in a notification* on the remedy itself.

A button sends its request from the phone straight to ClusterForge, not through the ntfy server. In the web app of ntfy it comes from your browser. So the phone has to reach the address: away from home that takes a VPN or a published address.

## How a button is protected

Nobody is signed in on the phone, so the button carries the permission itself: a key that ClusterForge puts in the notification.

- A key stands for one action on one problem. It cannot be used for anything else.
- It is signed with a key derived from the master key. Without the master key nobody can make one or change one.
- It works once. A second press does nothing and says so.
- It works for 24 hours after the notification was sent.
- *Remedy* runs only for a remedy that allows it, and that is checked again when the button is pressed. The guardrails of a remedy apply as for a click: the snapshot first, never two members of a cluster at once.
- Wrong keys from one address are slowed down.
- The key is in the body of the request, never in the address, so it does not end up in the access log of a proxy.

!!! warning "Who can read the notification can press the button"
    The key travels with the notification. Whoever can read the topic on your ntfy server can acknowledge the problem, keep it quiet for an hour and, where you allowed it, start the remedy.

    - Use an ntfy server you trust, and a topic that only you can read: protected with a token, not a public topic with a name others can guess.
    - Reach ClusterForge over https.
    - Allow *Remedy* only for a command that does no harm when it starts at a moment you did not choose, such as restarting a service.

## What you see afterwards

| Where | What |
| --- | --- |
| *Monitoring → Problems* | A comment on the problem by *button in the notification*, with the name of the channel. While a problem is kept quiet, its status reads *reminders quiet until* with the time |
| *Monitoring → Remediation* | The history shows that a run was started with a button, and from which channel |
| The logbook | The acknowledgement, the quiet hour and the run of the remedy, each with the button and its channel as who did it |

## API

A button sends `POST /api/v1/notify/button` with its key as the body, as plain text. The request needs no session.

| Answer | Meaning |
| --- | --- |
| 200 | Done, or nothing left to do: the button was used before, the problem is over, or someone acknowledged it already. `message` says which |
| 400 `invalid_button` | Not a key of this ClusterForge |
| 404 `plugin_off` | The plugin is off |
| 409 `refused` | The key is good and the action cannot be done now: the remedy does not allow the button, or a guardrail says not now. The button is not used up |
| 410 `button_expired` | The notification is older than 24 hours |
| 429 `rate_limited` | Too many requests from this address |

ntfy shows a success for 200 and a failure for every other answer.

An alert of ClusterForge itself goes out a few seconds before its problem is in the list. A press in those seconds answers 409, and the same button works a moment later.

In the rest of the API: `snoozed_until` on a problem (`GET /api/v1/monitor/problems`), `button` on a remedy and `via` on a run of a remedy. The event `monitor.problem_snoozed` records a quiet hour.

## Turning the plugin off

The buttons in notifications that were sent already stop working at once. A problem that is quiet stays quiet until its hour is over.
