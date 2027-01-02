  // the first time he turns autopilot on anywhere, it says what that does and asks
  function turnPilot(on, then) {
    if (!on || state.autopilot_known) { then(); return; }
    if (busy) return;
    askTo('Turn on autopilot?', [[async () => {
      try { await post('/api/autopilot-known', {}); } catch (e) { refuse(e.message); return; }
      // closed meanwhile, or taken by a second press
      if (!$('stopping').open) return;
      state.autopilot_known = true;
      $('stopping').close();
      then();
    }, 'Turn it on', 'The hub does not ask this again.']], 'You can turn it off at any time.', [
      el('li', '', 'Questions get the answer the agent recommends, whatever that does: a merge, a push or a deploy too.'),
      el('li', '', 'Where it recommends none, the agent decides by itself.'),
      el('li', '', `Each question stays open for ${settings.clock} seconds first. Press anything in it, and it waits for you.`),
      el('li', '', 'Permissions still wait for you.')]);
  }

  // in the Mac's own dialog, which the server opens. Past the queue, since it can stay open for long
  const pickFolder = async () => (await call('/api/pick-folder', {})).folder;
  function folderButton(pick, failed) {
    const b = el('button', 'tool', 'Add a folder…');
    b.type = 'button';
    b.tabIndex = -1;
    b.onmousedown = (e) => e.preventDefault();
    b.onclick = async () => {
      if (b.ariaDisabled) return;
      b.ariaDisabled = 'true';
      try { await pick(); } catch (e) { failed(e); } finally { b.ariaDisabled = null; }
    };
    return b;
  }
  const addFolder = folderButton(async () => {
    say('');
    const folder = await pickFolder();
    if (folder) say(`${folder} is added`);
    await poll();
  }, (e) => say(e.message, true));

  // what an empty page says until a first task is completed
  function firstSteps() {
    return [el('h2', '', 'Give the hub a first task'),
      el('p', 'guide', 'Type what should be done in the box at the bottom, such as “add a test for the parser in app”, and press Enter. An agent starts on it in that project, in a session of its own. What it does, asks and finishes shows here.'),
      state.folders.length ? el('p', 'guide', `It can work in ${state.folders.length === 1 ? 'one project, that of your open session' : `${state.folders.length} projects: those of your open sessions, and the ones in the same folders`}. You can add others.`, touch ? '' : addFolder) : '',
      el('p', 'guide', 'Agent sessions that were open before the hub was set up take part once you start them again.'),
      el('p', 'guide', 'For a question that needs no work, use Chat.')];
  }
  function withProject([title, ...rest]) {
    if (state.folders.length) return [title, ...rest];
    return [title, el('div', 'no-project', el('b', '', 'There is no project to work in yet'),
      el('p', '', `Pick a git project, or a folder that has some in it${touch ? ', in the settings on your Mac' : ''}. Those of your open sessions are found by themselves.`), touch ? '' : addFolder), ...rest];
  }

  // over the whole page until the hub is set up
  if (settings.setup) {
    const over = document.body.appendChild(el('dialog', 'setup'));
    over.ariaLabel = 'Set up agterm-hub';
    over.tabIndex = -1;
    let plan = null, key = '', at = 0, failed = '', working = false;
    // the keys of the page are for what stands under it
    over.addEventListener('keydown', (e) => e.stopPropagation());
    over.oncancel = (e) => e.preventDefault();
    ownEscape(over);
    const named = (c) => el('li', '', el('b', '', c.name), `: ${c.found}`, rendered(c.do));
    const step = (c) => {
      const n = el('details', '', el('summary', '', c.about));
      c.parts.forEach((p) => n.append(el('code', '', p.what), p.text ? el('pre', '', p.text) : ''));
      return n;
    };
    const part = (title, list, build) => list.length ? [el('h2', '', title), el('ul', '', ...list.map(build))] : [];
    // a look takes a second or two, and one that began before the last press is not drawn
    const look = async (picked = key) => {
      if (working) return;
      const mine = ++at;
      over.classList.add('looking');
      let next;
      try { next = await call('/api/setup', null, `&key=${encodeURIComponent(picked)}`); } catch (e) { next = { error: e.message }; }
      if (mine !== at) return;
      over.classList.remove('looking');
      key = picked;
      if (JSON.stringify(next) === JSON.stringify(plan) && !failed) return;
      plan = next;
      failed = '';
      drawSetup();
    };
    const run = async () => {
      if (working) return;
      working = true;
      at++;
      failed = '';
      drawSetup();
      try {
        await call('/api/setup', { key, plan: plan.plan });
        location.reload();
      } catch (e) {
        working = false;
        await look();
        failed = e.message;
        drawSetup();
      }
    };
    const keyField = () => {
      const field = el('input');
      field.id = 'setup-key';
      field.value = key;
      field.placeholder = 'ctrl+shift+h';
      field.spellcheck = false;
      const row = el('form', '', el('label', '', 'Another key'), field, button('tool', () => row.requestSubmit(), 'Use it'));
      row.firstChild.htmlFor = field.id;
      row.onsubmit = (e) => { e.preventDefault(); if (field.value.trim()) look(field.value.trim()); };
      return el('div', 'key', el('p', '', plan.taken[0].toUpperCase() + plan.taken.slice(1) + '.'), row);
    };
    const drawSetup = () => {
      const top = over.scrollTop, had = $('setup-key')?.value, here = over.contains(document.activeElement) && document.activeElement.id;
      const open = new Set([...over.querySelectorAll('details[open] > summary')].map((n) => n.textContent));
      const again = button('tool', () => look(), 'Look again');
      const go = button('tool begin', run, working ? 'Setting it up…' : plan?.changes?.length === 0 ? 'Start' : 'Set it up');
      const blocked = !plan || plan.error || plan.missing.length || plan.taken;
      go.disabled = working || !!blocked;
      over.replaceChildren(el('div', 'inner',
        el('h1', '', document.querySelector('header .mark').cloneNode(true), 'agterm-hub'),
        el('p', '', 'Give work to coding agents here. Each task gets a session of its own in this window, and this page shows what it does, asks you what it needs to know and tells how it came out.'),
        ...!plan ? [el('p', 'dim', 'Looking what is on this Mac…')] : plan.error ? [el('p', 'err', plan.error)] : [
          ...part('Do this first', plan.missing, named),
          // without what is missing the plan is not all of it
          ...plan.missing.length ? [] : [
            ...part('What setup adds to this Mac', plan.changes, (c) => el('li', '', step(c))),
            plan.taken ? keyField() : '',
            ...part('Stays as it is', plan.left, (c) => el('li', '', el('code', '', c.parts[0].what), el('p', '', c.about))),
          ],
          ...part('Recommended', plan.notes, named),
        ],
        failed ? el('p', 'err', failed) : '',
        el('div', 'below', go, again, el('p', 'dim', blocked && plan && !plan.error ? plan.missing.length ? 'Once this is done, this page shows what the setup adds to your Mac, and you can start it.' : 'Setup can begin once there is a free key.'
          : 'Then the hub starts its supervisor, an agent, in this session, and this page goes away for some seconds. If that agent asks something, answer it, and say yes to trust its folder. The page comes back after that.')),
        blocked ? '' : el('p', 'dim', 'To undo the setup later, run ', el('code', '', 'agterm-hub setup remove'), '.')));
      over.querySelectorAll('summary').forEach((n) => { n.parentNode.open = open.has(n.textContent); });
      over.scrollTop = top;
      if ($('setup-key') && had !== undefined) $('setup-key').value = had;
      for (const b of over.querySelectorAll('button')) b.tabIndex = 0;
      // never on the button that sets it up, which an Enter meant for the terminal would press
      (here && $(here) || over).focus({ preventScroll: true });
    };
    drawSetup();
    over.showModal();
    look();
    // he comes back from what he did about it
    window.addEventListener('focus', () => look());
  }
