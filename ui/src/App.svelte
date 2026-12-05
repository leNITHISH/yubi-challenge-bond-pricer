<!--
  App.svelte: the whole page, in three parts.
  1. <script>: the page's state (what the user typed, what the server said)
     and the functions that talk to the Go server. No pricing maths here:
     every number shown comes from POST /api/value.
  2. The HTML-like markup: the form, then the result tables. {#if} and
     {#each} blocks show or repeat parts depending on the state.
  3. <style>: how it looks (applies to this component only).
-->
<script>
  // $state(...) makes a variable "reactive": when it changes, the parts of
  // the page that use it redraw automatically.
  let samples = $state([]);       // term sheets shipped in data/bonds
  let curves = $state([]);        // zero curves shipped in data/curves
  let chosen = $state('');        // file name of the chosen sample
  let termSheet = $state('');     // the term sheet as editable JSON text
  let settle = $state('2025-03-03');
  let mode = $state('clean');     // 'yield', 'clean' or 'curve'
  let value = $state('100.00');   // the yield in % or the clean price
  let curve = $state('');
  let result = $state(null);      // the server's answer
  let error = $state('');
  let busy = $state(false);

  // Load the sample term sheets and curve names when the page opens.
  async function loadLists() {
    try {
      samples = await (await fetch('/api/samples')).json();
      curves = await (await fetch('/api/curves')).json();
      if (curves.length) curve = curves[0];
      if (samples.length) pick(samples[0].file);
    } catch (e) {
      error = 'Could not reach the server: ' + e;
    }
  }
  loadLists();

  // Put a sample's JSON into the text box.
  function pick(file) {
    chosen = file;
    const s = samples.find((x) => x.file === file);
    if (s) termSheet = JSON.stringify(s.term_sheet, null, 2);
  }

  // Send the request to the Go server and show what comes back.
  async function price() {
    error = '';
    result = null;
    let sheet;
    try {
      sheet = JSON.parse(termSheet);
    } catch (e) {
      error = 'The term sheet is not valid JSON: ' + e.message;
      return;
    }
    const body = { term_sheet: sheet, settle };
    if (mode === 'yield') body.yield_pct = Number(value);
    else if (mode === 'clean') body.clean = Number(value);
    else body.curve = curve;
    busy = true;
    try {
      const res = await fetch('/api/value', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      });
      const data = await res.json();
      if (!res.ok) error = data.error;
      else result = data;
    } catch (e) {
      error = 'Request failed: ' + e;
    } finally {
      busy = false;
    }
  }

  // Display helpers: formatting only, no calculation.
  const f4 = (x) => Number(x).toFixed(4);
  const f6 = (x) => Number(x).toFixed(6);
  const pct = (x) => (Number(x) * 100).toFixed(4);
</script>

<main>
  <h1>Bond pricer</h1>

  <section class="form">
    <label>
      Sample term sheet
      <select value={chosen} onchange={(e) => pick(e.target.value)}>
        {#each samples as s}
          <option value={s.file}>{s.file}</option>
        {/each}
      </select>
    </label>

    <label class="sheet">
      Term sheet (JSON, editable)
      <textarea rows="14" bind:value={termSheet} spellcheck="false"></textarea>
    </label>

    <div class="row">
      <label>Settlement <input type="date" bind:value={settle} /></label>
      <label>
        Price from
        <select bind:value={mode}>
          <option value="clean">clean price (solve yield)</option>
          <option value="yield">yield %</option>
          <option value="curve">zero curve</option>
        </select>
      </label>
      {#if mode === 'curve'}
        <label>
          Curve
          <select bind:value={curve}>
            {#each curves as c}<option value={c}>{c}</option>{/each}
          </select>
        </label>
      {:else}
        <label>{mode === 'yield' ? 'Yield %' : 'Clean price'} <input bind:value={value} inputmode="decimal" /></label>
      {/if}
      <button onclick={price} disabled={busy}>{busy ? 'Pricing…' : 'Price'}</button>
    </div>
  </section>

  {#if error}
    <p class="error">{error}</p>
  {/if}

  {#if result}
    {@const e = result.explain}
    <section>
      <h2>{e.bond_id}, settling {e.settlement}</h2>
      <div class="cards">
        <div><span>Yield</span>{f4(e.published.yield_pct)}%</div>
        <div><span>Clean</span>{f4(e.published.clean)}</div>
        <div><span>Accrued</span>{f4(e.published.accrued)}</div>
        <div><span>Dirty</span>{f4(e.published.dirty)}</div>
      </div>
      <p class="note">Method: {e.method}. Prices per 100 of outstanding face.
        {#if e.ex_interest}Ex-interest: the next coupon goes to the seller.{/if}</p>
      {#each e.warnings as w}<p class="warn">{w}</p>{/each}
    </section>

    <section>
      <h2>Explain: every cash flow</h2>
      <table>
        <thead>
          <tr><th>Kind</th><th>Due</th><th>Paid</th><th>Day-count fraction</th><th>Amount</th>
            <th>Exponent ({e.exponent_unit})</th><th>Discount factor</th><th>PV / 100</th></tr>
        </thead>
        <tbody>
          {#each e.rows as r}
            <tr class:seller={r.to_seller}>
              <td>{r.kind}</td><td>{r.due}</td><td>{r.paid}</td><td>{f6(r.day_count_fraction)}</td>
              <td>{Number(r.amount).toFixed(2)}</td>
              {#if r.to_seller}
                <td colspan="2">to seller (ex-interest)</td><td>0</td>
              {:else}
                <td>{f6(r.discount_exponent)}</td><td>{Number(r.discount_factor).toFixed(8)}</td><td>{f6(r.pv_per_100)}</td>
              {/if}
            </tr>
          {/each}
        </tbody>
        <tfoot>
          <tr><td colspan="7">Sum of PVs (server's total)</td><td>{f6(e.sum_pv)}</td></tr>
        </tfoot>
      </table>
      <p class="note">Published dirty {f4(e.published.dirty)} = clean {f4(e.published.clean)} + accrued {f4(e.published.accrued)};
        rounded sum of PVs {f4(e.sum_pv_rounded)}, difference {f4(e.rounding_residual)}.</p>
    </section>

    <section>
      <h2>Risk</h2>
      <div class="cards">
        <div><span>Macaulay (years)</span>{f4(result.risk.macaulay)}</div>
        <div><span>Modified</span>{f4(result.risk.modified)}</div>
        <div><span>Convexity</span>{f4(result.risk.convexity)}</div>
        <div><span>DV01 / 100</span>{f6(result.risk.dv01)}</div>
        <div><span>Elasticity to yield</span>{f4(result.risk.yield_elasticity)}</div>
      </div>
      <table>
        <thead><tr><th>Shift (bp)</th><th>Yield %</th><th>Full reprice</th><th>Duration estimate</th><th>Duration + convexity</th></tr></thead>
        <tbody>
          {#each result.risk.shocks as s}
            <tr><td>{s.shift_bp > 0 ? '+' : ''}{s.shift_bp}</td><td>{pct(s.yield)}</td><td>{f4(s.full)}</td>
              <td>{f4(s.duration_est)}</td><td>{f4(s.dur_conv_est)}</td></tr>
          {/each}
        </tbody>
      </table>
      {#if result.risk.skipped_bp}
        <p class="note">Shifts {result.risk.skipped_bp.join(', ')} bp skipped: the yield would leave the solver's range.</p>
      {/if}
    </section>

    {#if result.scenarios.length}
      <section>
        <h2>Call scenarios (yield to worst)</h2>
        <table>
          <thead><tr><th>Redeemed</th><th>On</th><th>At</th><th>Yield %</th><th>Clean</th><th></th></tr></thead>
          <tbody>
            {#each result.scenarios as s}
              <tr class:worst={s.worst}><td>{s.label}</td><td>{s.date}</td><td>{f4(s.redemption_price)}</td>
                <td>{s.note ?? f4(s.yield_pct)}</td><td>{f4(s.clean)}</td><td>{s.worst ? 'worst' : ''}</td></tr>
            {/each}
          </tbody>
        </table>
      </section>
    {/if}
  {/if}
</main>

<style>
  main { max-width: 72rem; margin: 1.5rem auto; padding: 0 1rem; font-family: system-ui, sans-serif; color: #1d2433; }
  h1 { margin-bottom: 0.5rem; }
  h2 { font-size: 1.1rem; margin: 1.5rem 0 0.5rem; }
  label { display: flex; flex-direction: column; gap: 0.25rem; font-size: 0.85rem; color: #4a5568; }
  .form { display: grid; gap: 0.75rem; }
  .row { display: flex; flex-wrap: wrap; gap: 1rem; align-items: end; }
  textarea { font-family: ui-monospace, monospace; font-size: 0.8rem; width: 100%; box-sizing: border-box; }
  input, select, textarea, button { font-size: 0.95rem; padding: 0.35rem; }
  button { background: #2b5cad; color: white; border: none; border-radius: 4px; padding: 0.5rem 1.25rem; cursor: pointer; }
  button:disabled { opacity: 0.6; }
  .error { background: #fdecec; color: #8a1c1c; padding: 0.6rem; border-radius: 4px; }
  .warn { color: #8a5a00; font-size: 0.85rem; }
  .note { font-size: 0.85rem; color: #4a5568; }
  .cards { display: flex; flex-wrap: wrap; gap: 0.75rem; }
  .cards div { background: #f2f5fa; border-radius: 6px; padding: 0.5rem 0.9rem; font-size: 1.15rem; font-variant-numeric: tabular-nums; }
  .cards span { display: block; font-size: 0.75rem; color: #4a5568; }
  table { border-collapse: collapse; width: 100%; font-size: 0.85rem; font-variant-numeric: tabular-nums; }
  th, td { border-bottom: 1px solid #e2e8f0; padding: 0.3rem 0.5rem; text-align: right; }
  th:first-child, td:first-child { text-align: left; }
  tfoot td { font-weight: 600; }
  tr.seller td { color: #8a8f99; font-style: italic; }
  tr.worst td { background: #fff4d6; }
</style>
