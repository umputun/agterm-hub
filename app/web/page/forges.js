  // the lists before their first check, and who judges them
  // those whose first check was asked for since the load
  const looksFirst = new Set();
  const checkTitle = () => `Check again now. Judged by ${state.attention.judge}`;
  function firstLook() {
    const { id, opened, judge, setting } = state.attention;
    // a list can come up without a press on its tab, such as when the one he was at leaves the window
    if (!opened && view === 'attention' && !looksFirst.has(id)) {
      looksFirst.add(id);
      post('/api/check', { list: id, pressed: false }).catch((e) => say(e.message, true));
    }
    return `Looking here for the first time, which can take a while. Judged by ${judge}, see the setting “${setting}”.`;
  }
