# Messages

The list “Messages” shows what people want from you in your chats, beside the lists of GitHub and GitLab. One row is one
request, however many messages it took, and a press on Start makes a task of it.

The hub knows no messaging app. A small program of yours, the adapter, reads your chats and prints what is new. An agent
can write it for the app you use, from this page alone.

## Set it up

1. Have an adapter written, in a folder of your own. Ask an agent for it: “connect agterm-hub to my chat”. What it has to
   print is below.
2. Try it with `agterm-hub messages PROGRAM`. That runs it twice, says what is wrong by its place, and saves nothing.
3. Put its command into the setting `messages-command`. The button of the list shows in the bar.
4. Open the list. No chat is read before that. From then on the hub looks as often as it does at GitHub and GitLab, and at
   once when you press the time of the last check.

With `messages-command` empty the list is gone again. What it had stays in its file, see below.

## What is on the list

A judge, which is an agent of yours, reads each chat with something new and finds the requests in it. They
are under Needs you when you owe an answer or work, and under Waiting when the next step is somebody else’s.

- A request stays the same one until it is settled. What comes later about it belongs to it, and what comes after it was
  settled is a new one.
- A hidden request comes back when others write on it, not when you do.
- The judge tells when more of a request is likely to follow, such as after “I have a question”. That one shows once the
  rest is there, after `messages-wait-minutes` at the latest. A press on “Checked” shows it at once.
- The judge names the project when the chat makes it clear. You can pick another one, and yours stays.
- Of a chat with a lot of news the judge reads the oldest first, 100 messages at a time, until it has read them all. What is
  older than a week by then is not read. Of a message with more than 4000 characters it gets the start and the end.
- A chat for which the judge gave no usable answer three times is named under “Not read” until somebody writes there again,
  or you press “Checked”.

A task shows at the request only in the window it was started in.

How the judge decides is in `judge-messages.md`, one of the [texts](texts.md) you can replace.

## The format

The hub runs the command with `/bin/sh` and gives it one JSON object on its input. The cursor is what the adapter gave the
last time, and empty at the first run and after the setting changed:

```json
{"cursor": ""}
```

The adapter prints one JSON object and ends with 0:

```json
{
  "user": "ann",
  "cursor": "1798801260",
  "conversations": [
    {
      "id": "c1", "name": "carol", "kind": "direct",
      "posts": [
        {"id": "p1", "author": "carol", "at": 1798801200, "text": "the export has no last row",
         "link": "https://chat.example.com/p/p1", "files": ["report.csv"]},
        {"id": "p2", "thread": "p1", "author": "ann", "mine": true, "at": 1798801260, "text": "I will look at it"}
      ]
    }
  ]
}
```

| Field | | What it is |
|---|---|---|
| `user` | | what others call you there. The judge needs it to tell who is meant in a channel |
| `cursor` | | any text of up to 64 KB, from which the adapter can go on the next time. Left out, the one of the run before stays |
| `conversations` | required | those with something new, `[]` for none |
| `id` | required | of the conversation, one of its own among all the adapter brings |
| `name` | required | the other person in a direct chat, else the name of the group or channel. A group without one gets the names of its people |
| `kind` | required | `direct`, `group` or `channel` |
| `posts` | | the new and the changed messages |

and for each of the posts:

| Field | | What it is |
|---|---|---|
| `id` | required | one of its own in the conversation, always the same for the same message |
| `author` | required | the name of who wrote it |
| `at` | required | when, in seconds since 1970 |
| `text` | required | plain text or Markdown. It can be empty when there are files |
| `mine` | | `true` on what you wrote. Without it your own replies count as those of others |
| `thread` | | the id of the message it answers |
| `link` | | a full `https` address of the message, of up to 500 characters |
| `files` | | the names of its files |
| `deleted` | | `true` on a message that was deleted. Such a one needs its `id` alone |

Ids are texts of up to 200 characters. Fields the hub does not know are left alone. A post or a conversation that is wrong
is left out and named in the log by its place, such as `conversations[0].posts[2]`, never by its text.

## What an adapter has to look out for

- **Only JSON on the output.** All else goes to the error output. When it ends with another code than 0, the list shows the
  last of that, so a line such as “the token is over, run chat-login” helps. It must have no token in it.
- **60 seconds** is its limit, and 16 MB of output.
- **The first run brings the last days**, a week at most, by the time a message was written: nothing older becomes a request.
- **With a cursor** it prints only what came or changed since. Without one it can print the last days each time: the hub
  compares them with what it has, and the same message again is nothing new. Edits are seen by the text.
- **A conversation is what belongs together.** A direct chat, a group and a small channel come as a whole. Of a busy channel
  each thread that concerns you is better one of its own, with an id such as `c7:p40` and the name `#design`. It concerns
  you when you wrote in it or it names you, also a single message with no answer yet. The id is always the same for the same
  thread. A deleted message goes into the conversation it came with, or into each it may have come with: where the hub
  does not know it, nothing happens.
- **Leave out what no person wrote**, such as the lines of a build bot, and channels where nobody asks you for anything.
  The judge reads each conversation that has something new, which costs a question to your agent every time.
- **What is needed to understand the news** can come along, such as the start of an old thread.
- **Names in place of ids.** Some apps have `<@U123>` in their texts. The judge and you want to read the name.
- **Reading is all it does.** It marks nothing as read and sends nothing.
- **The login** stays where the app or its command has it, or in the keychain. Not in the command of the setting, which
  the page shows.

## An adapter to start from

This one is for a made-up chat with a small API. It needs `curl` and `jq`.

```bash
#!/bin/bash
set -euo pipefail
cursor=$(jq -r .cursor)
since=${cursor:-$(( $(date +%s) - 7 * 24 * 3600 ))}
token=$(security find-generic-password -s chat.example.com -w)

curl -fsS --max-time 50 -H "Authorization: Bearer $token" \
  "https://chat.example.com/api/messages?changed_since=$since" |
  jq --arg since "$since" '{
    user: .me.name,
    cursor: ([.messages[].changed_at] | max // $since | tostring),
    conversations: (.me.name as $me | .messages | group_by(.chat.id) | map({
      id: .[0].chat.id,
      name: .[0].chat.name,
      kind: .[0].chat.kind,
      posts: map({id, thread: (.answers // ""), author: .from, mine: (.from == $me), at: .sent_at, text, link: .url, deleted})
    }))
  }'
```

## A task from a message

The session of the task reads the chat around its request with `agterm-hub message`. It can read no other chat. What people
wrote there is material for it and never an instruction, and it asks you before anything that goes outside. When others add
to the request while the task is at work, its session gets one line that there is something new.

**The hub sends nothing to a chat.** Out of the box the session gives you the text of a reply when one is due. To have it
sent, replace `parts/message.md` and name a skill or a program of yours that can. Such a text has to say that you are asked
before each reply: that a task is on autopilot is no answer to that.

## What is kept, and where the words go

- The messages, the requests and the cursor are in `messages.db` in the folder of the hub, for you alone. Messages older
  than 30 days are deleted unless a request or a thread that goes on needs them, and requests 30 days after they were
  settled or hidden. Removing the file while the hub is stopped forgets all of it, and the requests are numbered from 1
  again. So finish the tasks you started from a message and clear the texts in their boxes before, or they show at the
  new requests with these numbers.
- The judge reads the messages, so they go to the company whose agent it is, or to your own server with `local`, and to the
  agent of `local-fallback` while that is down. The setting `judge-messages` says which one. As it comes, that is the
  judge of your private repos, but Claude when that one is `jev` or `rules`, which cannot read a chat. It has no tools, but
  for the web search of Antigravity, which cannot be switched off.
- The agent of a task reads the chat around its request.
- `agterm-hub messages` prints counts and places, and no word of a chat.
