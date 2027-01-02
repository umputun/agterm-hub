# Shortcuts of the page

- The page uses no default shortcut of agterm, so the two never collide. ⌃⇥ is the one exception, and only while the user
  has switched it on in the settings.
- agterm's defaults are in `defaultChord` in `agtermCore/Sources/agtermCore/Action.swift` of
  [agterm](https://github.com/umputun/agterm). Look there before you give the page a new key. The user can change them in
  `keymap.conf`, so `agtermctl keymap list` shows one setup and not the defaults.
- ⌃ with a letter is the usual form here. ⌃P is agterm's, and so is ⌘ or ⌃ with ⌥, and ⌘ with ⇧ or ⌃. `agterms` in the
  page tells these apart: a handler that looks at a key such as Enter or an arrow asks it first.
- With the cursor on an option of a card the page stops the arrows of agterm and does nothing with them: WebKit would pick
  the next option.
- An open menu holds back every key without ⌘, so that none of them types into the box behind it. It acts on none of
  agterm's.
- `TestKey_TheShortcutsOfAgtermAreNotUsedHere` has the list of the defaults. A new default of agterm goes into it, and a
  new dialog or form with keys of its own gets a case.
