import { Call } from '/wails/runtime.js';

const $ = id => document.getElementById(id);
const escapeHTML = value => String(value ?? '').replace(/[&<>"']/g, x => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[x]));
const call = (method, ...args) => Call.ByName(`main.App.${method}`, ...args);
const types = {text:'文本',number:'数值',bool:'布尔',date:'日期',formula:'公式',mixed:'混合',blank:'空列'};
const kinds = {pending:'请选择规则',text:'测试文本',name:'测试姓名',address:'测试地址',phone:'测试电话（000 前缀）',email:'测试邮箱',number:'随机数值',bool:'随机布尔值',enum:'指定枚举',id:'主键（唯一映射）',foreign:'关联主键',date:'随机日期',after:'基于日期生成后置日期',formula:'自定义计算公式',source_formula:'保留并重算原公式',typed:'按单元格原类型生成',keep:'原样保留列值',blank:'全部置空'};
let fieldIssue = null, rulesByKey = new Map();
let book = null, config = null, currentSheet = '', currentKey = '', result = null, activeTab = 'rules', busy = false, dirty = false;
let step = 1;

function status(text) { $('status').textContent = text; }
function errorMessage(error) { if (typeof error === 'string') return error; return error?.message || error?.cause?.message || String(error); }
function showError(error) { $('error-text').textContent = errorMessage(error); if (!$('error-dialog').open) $('error-dialog').showModal(); }
async function run(label, action) {
  if (busy) return;
  busy = true; $('busy-text').textContent = label; $('busy').hidden = false;
  try { return await action(); } catch (error) { showError(error); } finally { busy = false; $('busy').hidden = true; }
}
function invalidate() {
  result = null;
  setStep(2);
}
function indexRules() { rulesByKey = new Map(config.rules.map(rule => [rule.key, rule])); }
function ruleFor(key) { return rulesByKey.get(key); }
function fieldState({key, covered}) {
  if (covered) return ['被合并覆盖', 'ok'];
  const rule = ruleFor(key);
  if (fieldIssue?.key === key) return ['校验失败', 'error'];
  if (!rule || rule.kind === 'pending') return ['待配置', 'pending'];
  return rule.confirmed ? ['已确认', 'ok'] : ['待确认', 'pending'];
}
function pendingColumns() {
  return book.sheets.flatMap(sheet => config.sheets.includes(sheet.name)
    ? sheet.columns.filter(col => fieldState(col)[1] !== 'ok') : []);
}
function updateActions() {
  const pending = pendingColumns();
  $('pending-count').textContent = config.sheets.length ? (pending.length ? '还剩 ' + pending.length + ' 处待处理' : '字段规则已确认') : '请选择要导出的工作表';
  const incomplete = pending.length > 0;
  $('next-pending').disabled = !incomplete;
  $('generate').disabled = dirty || !config.sheets.length || incomplete || !config.reviewed;
  $('generate').textContent = result ? '查看预览' : '生成并校验预览';
  $('generate').classList.toggle('primary', !$('generate').disabled);
  $('generate').classList.toggle('secondary', $('generate').disabled);
  $('next-pending').classList.toggle('primary', incomplete);
  $('next-pending').classList.toggle('secondary', !incomplete);
}
function focusField(col) {
  currentSheet = col.sheet;
  currentKey = col.key;
  setTab('rules');
  renderSheets(); renderFields(); renderEditor();
  const row = [...$('field-rows').children].find(item => item.dataset.key === col.key);
  row?.focus();
}
function refreshRules(message) {
  config.reviewed = false;
  $('reviewed').checked = false;
  invalidate();
  renderSheets(); renderFields(); renderEditor();
  status(message);
}
function selectedSheet() { return book.sheets.find(s => s.name === currentSheet); }
function columns() { return book.sheets.flatMap(s => s.columns); }
function editorError(message) { $('editor-error').textContent = message; }
function markDirty() {
  dirty = true;
  $('discard-rule').hidden = false;
  $('editor-feedback').textContent = '有未应用的修改。';
  editorError('');
  invalidate();
}
function guardDirty() {
  if (!dirty) return true;
  setTab('rules');
  $('editor-feedback').textContent = '请先应用或放弃当前字段的修改。';
  $('apply-rule').focus();
  return false;
}
function setStep(nextStep) {
  step = nextStep;
  for (let i = 1; i <= 3; i++) {
    const indicator = $('step' + i);
    indicator.classList.toggle('active', i === step);
    if (i === step) indicator.setAttribute('aria-current', 'step');
    else indicator.removeAttribute('aria-current');
  }
  $('welcome').hidden = step !== 1;
  $('workspace').hidden = step === 1;
  $('review-panel').hidden = step !== 2;
  $('pending-count').hidden = step !== 2;
  $('previous-step').hidden = step === 1;
  $('previous-step').setAttribute('aria-label', step === 3 ? '上一步，返回确认替换规则' : '上一步，返回选择工作簿');
  $('resume-workbook').hidden = step !== 1 || !book;
  $('next-pending').hidden = $('generate').hidden = step !== 2;
  $('export').hidden = step !== 3;
  $('export').disabled = step !== 3 || !result;
  if (step > 1) {
    setTab(step === 3 ? 'preview' : 'rules');
    updateActions();
  }
}
function loadSession(session) {
  if (!session) return;
  book = session.book; config = session.config; config.sheets ||= []; indexRules(); result = null; fieldIssue = null; dirty = false;
  currentSheet = config.sheets[0] || book.sheets[0].name;
  currentKey = book.sheets.find(s => s.name === currentSheet).columns[0]?.key || '';
  $('book-name').textContent = book.name;
  $('preserve-blanks').checked = config.preserveBlanks; $('keep-formulas').checked = config.keepFormulas; $('reviewed').checked = false; config.reviewed = false;
  setStep(2); renderSheets(); renderFields(); renderEditor();
  status(`已读取 ${book.sheets.length} 张工作表。仅展示结构；请逐列检查关联、枚举和业务约束。`);
}
function renderSheets() {
  $('sheet-list').innerHTML = book.sheets.map(sheet => {
    const included = config.sheets.includes(sheet.name);
    const pending = included ? sheet.columns.filter(col => fieldState(col)[1] !== 'ok').length : 0;
    return `<div class="sheet-item ${sheet.name === currentSheet ? 'current' : ''}" data-sheet="${escapeHTML(sheet.name)}"><input type="checkbox" aria-label="导出 ${escapeHTML(sheet.name)}" ${config.sheets.includes(sheet.name) ? 'checked' : ''}><div tabindex="0" role="button" aria-label="配置 ${escapeHTML(sheet.name)}"><strong>${escapeHTML(sheet.name)}</strong><small>${sheet.rows} 行 · ${sheet.columns.length} 列${sheet.hidden ? ' · 原隐藏表' : ''}</small><small class="sheet-progress ${pending ? 'state-pending' : ''}">${included ? (pending ? pending + ' 列待处理' : '已完成') : '不导出'}</small></div></div>`;
  }).join('');
  for (const item of $('sheet-list').children) {
    item.querySelector('input').onchange = event => {
      const name = item.dataset.sheet;
      if (!guardDirty()) { event.target.checked = config.sheets.includes(name); return; }
      if (event.target.checked) config.sheets.push(name); else config.sheets = config.sheets.filter(s => s !== name);
      fieldIssue = null;
      refreshRules('导出范围已更新。');
      [...$('sheet-list').children].find(sheet => sheet.dataset.sheet === name)?.querySelector('input').focus();
    };
    const select = () => { if (!guardDirty()) return; currentSheet = item.dataset.sheet; currentKey = selectedSheet().columns[0]?.key || ''; renderSheets(); renderFields(); renderEditor(); if (activeTab === 'preview') renderPreview(); };
    item.querySelector('div').onclick = select;
    item.querySelector('div').onkeydown = event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); select(); } };
  }
}
function renderFields() {
  const sheet = selectedSheet();
  $('sheet-title').textContent = sheet.name;
  $('sheet-subtitle').textContent = `${sheet.rows} 条数据 · ${sheet.columns.length} 个字段${config.sheets.includes(sheet.name) ? '' : ' · 当前表不导出'}`;
  const configurable = sheet.columns.filter(col => !col.covered);
  const reviewed = configurable.filter(col => fieldState(col)[1] === 'ok').length;
  $('rule-count').textContent = `${reviewed}/${configurable.length}`;
  $('field-rows').innerHTML = sheet.columns.map(col => {
    const rule = ruleFor(col.key); const [label, state] = fieldState(col);
    const method = col.covered ? '—' : (kinds[rule?.kind] || '尚未配置');
    return `<tr data-key="${escapeHTML(col.key)}" tabindex="0" aria-label="${col.covered ? '查看' : '设置'} ${escapeHTML(col.name)}" class="${col.key === currentKey ? 'selected' : ''}"><td><div class="field-name"><span class="column-letter">${escapeHTML(col.letter)}</span><strong>${escapeHTML(col.name)}</strong></div></td><td><span class="type-tag">${types[col.type] || col.type}</span></td><td>${escapeHTML(method)}</td><td><span class="${col.covered ? 'type-tag' : 'state-' + state}">${label}</span></td></tr>`;
  }).join('');
  for (const row of $('field-rows').children) {
    const select = () => { if (row.dataset.key === currentKey) return; if (!guardDirty()) return; currentKey = row.dataset.key; renderFields(); renderEditor(); return true; };
    row.onclick = select; row.onkeydown = event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); if (select()) [...$('field-rows').children].find(item => item.dataset.key === currentKey)?.focus(); } };
  }
}
function renderEditor() {
  const col = columns().find(c => c.key === currentKey);
  const configurable = col && !col.covered;
  $('rule-form').hidden = !configurable; $('editor-empty').hidden = !!configurable; dirty = false;
  $('editor-letter').textContent = col ? `${col.letter} 列` : '';
  if (!configurable) {
    $('editor-empty').textContent = col ? '该列的数据单元格均被合并区域覆盖，无需设置规则。' : '选择左侧字段，设置替换规则。';
    return;
  }
  const rule = ruleFor(col.key);
  $('editor-name').textContent = col.name;
  $('editor-meta').textContent = `${types[col.type]} · ${col.nonEmpty} 个非空值${col.formulaCount ? ` · ${col.formulaCount} 个原公式` : ''}`;
  $('rule-kind').innerHTML = Object.entries(kinds).map(([value,label]) => `<option value="${value}" ${rule.kind === value ? 'selected' : ''}>${label}</option>`).join('');
  $('editor-feedback').textContent = ''; $('discard-rule').hidden = true;
  editorError(fieldIssue?.key === col.key ? fieldIssue.message : '');
  renderOptions(rule);
}
function input(id,label,value,type='text',extra='') { return `<label for="${id}">${label}</label><input id="${id}" type="${type}" value="${escapeHTML(value)}" ${extra}>`; }
function refs(rule, predicate) {
  const options = columns().filter(col => !col.covered && col.key !== currentKey && config.sheets.includes(col.sheet) && predicate(col));
  return `<label for="option-reference">基准字段</label><select id="option-reference"><option value="">请选择</option>${options.map(col => `<option value="${escapeHTML(col.key)}" ${col.key === rule.reference ? 'selected' : ''}>${escapeHTML(col.sheet)} / ${escapeHTML(col.name)} [${col.letter}]</option>`).join('')}</select>`;
}
function renderOptions(rule) {
  let html = '';
  switch (rule.kind) {
    case 'pending': html = '<p class="hint">ID 与公式需要明确配置。请选择规则后再确认。</p>'; break;
    case 'text': html = input('option-prefix','测试文本前缀',rule.prefix) + '<p class="hint">按“前缀_列字母_行号”生成，原文字不复制。</p>'; break;
    case 'number': html = `<div class="pair">${input('option-min','最小值',rule.min,'number','step="any"')}${input('option-max','最大值',rule.max,'number','step="any"')}</div>` + input('option-decimals','小数位',rule.decimals,'number','min="0" max="6"'); break;
    case 'id': html = input('option-prefix','测试 ID 前缀',rule.prefix || 'TEST') + `<label class="check-line" style="margin-top:16px"><input id="option-numeric" type="checkbox" ${rule.numericId ? 'checked' : ''}><span>使用数值型 ID</span></label><p class="hint">主键必须唯一。跨表引用请选择“关联主键”。数值型 ID 使用新的 12 位编号；文本 ID 包含随机前缀。</p>`; break;
    case 'foreign': html = refs(rule, c => ruleFor(c.key)?.kind === 'id') + '<p class="hint">根据原值查找目标主键，再使用相同的虚构 ID。找不到关联时停止导出。原字段与目标主键的类型需一致。</p>'; break;
    case 'enum': html = `<label for="option-value-type">枚举数据类型</label><select id="option-value-type">${[['text','文本'],['number','数值'],['bool','布尔']].map(([value,label])=>`<option value="${value}" ${(rule.valueType || 'text')===value?'selected':''}>${label}</option>`).join('')}</select><label for="option-values">可交付的枚举值，每行一个</label><textarea id="option-values" rows="6">${escapeHTML((rule.values || []).join('\n'))}</textarea><p class="hint">循环生成各类别，不保留原类别占比。布尔值填写 true / false。请填写允许下游看到的业务枚举。</p>`; break;
    case 'date': html = input('option-start','开始日期',rule.start,'date') + input('option-end','结束日期',rule.end,'date'); break;
    case 'after': html = refs(rule,c => c.sheet === currentSheet && ['date','after'].includes(ruleFor(c.key)?.kind)) + `<div class="pair">${input('option-min','最少间隔天数',rule.min,'number','min="0" step="1"')}${input('option-max','最多间隔天数',rule.max,'number','min="0" step="1"')}</div><p class="hint">在同一行的基准日期之后生成，允许 0 天。不保留原始日期间隔。</p>`; break;
    case 'formula': html = `<label for="option-expression">新的 Excel 公式</label><textarea id="option-expression" rows="4" spellcheck="false">${escapeHTML(rule.expression)}</textarea><p class="hint">用 {列字母} 引用同一行。例如 ROUND({C}*{D},2)。列字母以原表为准。可用 SUM、ROUND、IF、MIN、MAX 等常用函数。先在本机重算校验，失败时停止导出。</p>`; break;
    case 'source_formula': {
      const col = columns().find(c => c.key === currentKey);
      html = '<p class="hint">该列原公式将保留，并使用虚构值重新计算。请检查本地原文件中的全部公式和数字常量。含文本常量、外部链接、结构化引用及未支持函数的公式会被拒绝。</p>' + `<pre class="formula-sample">${escapeHTML((col.formulaSamples || []).join('\n'))}</pre><p class="hint">上方最多展示 3 个公式样例，不代表该列全部公式。</p>`;
      break;
    }
    case 'name': html = '<p class="hint">生成“测试人员000001”等明确的虚构姓名，不依赖姓名识别模型。</p>'; break;
    case 'address': html = '<p class="hint">生成“测试市测试区测试路…”地址。此格式便于开发，不能用于真实行政区划校验。</p>'; break;
    case 'phone': html = '<p class="hint">生成 11 位、000 开头的测试号码。不会生成可拨打的正常手机号；真实手机号校验逻辑需要另备测试用例。</p>'; break;
    case 'email': html = '<p class="hint">生成 test000001@example.invalid，保留邮箱结构。</p>'; break;
    case 'bool': html = '<p class="hint">独立生成 true / false，可能与原布尔值偶然相同。不保留原比例或与状态的关联。</p>'; break;
    case 'typed': html = '<p class="hint">分别生成数值、布尔、日期或文本。混合列中的公式不会复制；若需要计算，请单独配置公式规则。</p>'; break;
    case 'keep': html = '<p class="hint">逐行保留该列原值及空值。预览和导出会包含原始数据，请确认这些值允许交付。含公式的列请使用公式规则。</p>'; break;
    case 'blank': html = '<p class="hint">数据区域全部置空，表头保留。</p>'; break;
  }
  $('rule-options').innerHTML = html;
  for (const field of $('rule-options').querySelectorAll('input,select,textarea')) field.addEventListener('input',markDirty);
}
function readDraft() {
  const rule = {...ruleFor(currentKey),kind:$('rule-kind').value,confirmed:false};
  if ($('option-prefix')) rule.prefix = $('option-prefix').value;
  if ($('option-min')) rule.min = Number($('option-min').value);
  if ($('option-max')) rule.max = Number($('option-max').value);
  if ($('option-decimals')) rule.decimals = Number($('option-decimals').value);
  if ($('option-numeric')) rule.numericId = $('option-numeric').checked;
  if ($('option-reference')) rule.reference = $('option-reference').value;
  if ($('option-start')) rule.start = $('option-start').value;
  if ($('option-end')) rule.end = $('option-end').value;
  if ($('option-values')) rule.values = $('option-values').value.split(/\r?\n/).map(x => x.trim()).filter(Boolean);
  if ($('option-value-type')) rule.valueType = $('option-value-type').value;
  if ($('option-expression')) rule.expression = $('option-expression').value.trim();
  return rule;
}
function setTab(tab) {
  activeTab = tab; $('rules-view').hidden = tab !== 'rules'; $('preview-view').hidden = tab !== 'preview';
  $('tab-rules').classList.toggle('selected',tab === 'rules'); $('tab-preview').classList.toggle('selected',tab === 'preview');
  $('tab-rules').setAttribute('aria-selected',String(tab === 'rules')); $('tab-preview').setAttribute('aria-selected',String(tab === 'preview'));
  if (tab === 'preview') renderPreview();
}
function renderPreview() {
  if (!result) { $('preview-summary').textContent = '尚未生成预览。确认规则后，点击“生成并校验预览”。'; $('preview-table').replaceChildren(); return; }
  const sheet = result.preview.find(s => s.name === currentSheet);
  if (!sheet) { $('preview-summary').textContent = '当前工作表未选中，不包含在本次生成结果中。'; $('preview-table').replaceChildren(); return; }
  $('preview-summary').textContent = `已生成 ${result.sheets} 张表、${result.cells} 个非空值。${result.relationCount} 个关联已匹配，${result.formulaCount} 个公式已重新计算。`;
  const width = sheet.headers.length;
  const mergedCells = new Map();
  for (const merge of sheet.merges || []) {
    for (let row = merge.row; row < merge.row + merge.rowSpan; row++) {
      for (let col = merge.column; col < merge.column + merge.colSpan; col++) {
        mergedCells.set(row * width + col, row === merge.row && col === merge.column ? merge : null);
      }
    }
  }
  const renderRow = (values, row, tag) => values.map((value, col) => {
    const merge = mergedCells.get(row * width + col);
    if (merge === null) return '';
    const span = merge ? ` rowspan="${merge.rowSpan}" colspan="${merge.colSpan}"` : '';
    const empty = value == null ? ' class="empty-value"' : '';
    return `<${tag}${span}${empty}>${value == null ? '空值' : escapeHTML(value)}</${tag}>`;
  }).join('');
  $('preview-table').innerHTML = `<thead><tr>${renderRow(sheet.headers, -1, 'th')}</tr></thead><tbody>${sheet.rows.map((row, i) => `<tr>${renderRow(row, i, 'td')}</tr>`).join('')}</tbody>`;
}

$('open-first').onclick = $('open-another').onclick = () => { if (!guardDirty()) return; const row = Number($('header-row').value); if (!Number.isInteger(row) || row < 1 || row > 100) return showError('表头行必须为 1 到 100 的整数。'); run('正在读取工作簿',async () => loadSession(await call('OpenWorkbook',row))); };
$('demo-first').onclick = $('demo-again').onclick = () => { if (!guardDirty()) return; run('正在打开虚构演示',async () => loadSession(await call('LoadDemo'))); };
$('previous-step').onclick = () => {
  if (!guardDirty()) return;
  setStep(step - 1);
  if (step === 1) {
    status(`当前工作簿「${book.name}」及其规则已保留。`);
    $('open-first').focus();
  } else {
    status('已返回字段规则。规则未修改时可继续查看当前预览。');
    $('tab-rules').focus();
  }
};
$('resume-workbook').onclick = () => {
  setStep(2);
  status(`继续配置「${book.name}」。`);
  $('tab-rules').focus();
};
$('rule-kind').onchange = () => { const rule = {...ruleFor(currentKey),kind:$('rule-kind').value}; renderOptions(rule); markDirty(); };
$('discard-rule').onclick = () => { renderEditor(); updateActions(); $('rule-kind').focus(); };
$('rule-form').onsubmit = event => {
  event.preventDefault();
  const rule = readDraft();
  rule.confirmed = event.submitter?.id !== 'apply-unconfirmed';
  run('正在检查字段规则', async () => {
    const message = await call('ValidateRule', config, rule);
    if (message) {
      editorError(message);
      return;
    }
    config.rules = config.rules.map(existing => existing.key === currentKey ? rule : existing);
    rulesByKey.set(rule.key, rule);
    dirty = false;
    fieldIssue = null;
    refreshRules(rule.confirmed ? '字段规则已确认。' : '字段规则已应用，等待确认。');
    if (rule.confirmed) (pendingColumns().length ? $('next-pending') : $('reviewed')).focus();
  });
};
$('next-pending').onclick = () => {
  if (!guardDirty()) return;
  const pending = new Set(pendingColumns().map(col => col.key));
  const ordered = columns();
  const at = ordered.findIndex(col => col.key === currentKey);
  const target = [...ordered.slice(at + 1), ...ordered.slice(0, at + 1)].find(col => pending.has(col.key));
  if (target) focusField(target);
};
$('confirm-suggested').onclick = () => {
  if (!guardDirty()) return;
  const safe = ['text','name','address','phone','email','number','bool','typed','blank'];
  let count = 0;
  for (const col of selectedSheet().columns) {
    if (col.covered) continue;
    const rule = ruleFor(col.key);
    if (safe.includes(rule.kind) && !rule.confirmed && fieldIssue?.key !== col.key) { rule.confirmed = true; count++; }
  }
  if (count) refreshRules('已确认 ' + count + ' 个普通字段建议。');
  else status('当前工作表没有可批量确认的普通字段建议。');
};
$('tab-rules').onclick = () => { if (guardDirty()) setStep(2); };
$('tab-preview').onclick = () => {
  if (!guardDirty()) return;
  if (result) setStep(3);
  else setTab('preview');
};
for (const [id,key] of [['preserve-blanks','preserveBlanks'],['keep-formulas','keepFormulas'],['reviewed','reviewed']]) $(id).onchange = () => {
  if (!guardDirty()) { $(id).checked = config[key]; return; }
  config[key] = $(id).checked;
  if (key === 'reviewed') {
    invalidate();
  } else {
    fieldIssue = null;
    refreshRules('交付选项已更新，请重新确认。');
  }
};
$('generate').onclick = () => {
  if (!guardDirty()) return;
  if (result) {
    setStep(3);
    status('已打开当前预览。');
    $('tab-preview').focus();
    return;
  }
  run('正在生成并校验测试数据', async () => {
    const response = await call('GeneratePreview', config);
    if (response.fieldKey) {
      const col = columns().find(column => column.key === response.fieldKey);
      if (!col) throw new Error(response.message);
      fieldIssue = {key: col.key, message: response.message};
      focusField(col);
      updateActions();
      status('校验失败，请检查所选字段。');
      return;
    }
    fieldIssue = null;
    result = response.result;
    if (!result.preview.some(sheet => sheet.name === currentSheet)) {
      currentSheet = result.preview[0].name;
      currentKey = selectedSheet().columns[0]?.key || '';
    }
    renderSheets(); renderFields(); renderEditor();
    setStep(3);
    $('tab-preview').focus();
    status('校验完成。请查看各工作表的生成预览，再导出 Excel。');
  });
};
$('export').onclick = () => run('正在保存测试数据',async () => { const path = await call('Export',config); if (path) status(`已保存：${path}`); });
$('save-config').onclick = () => { if (!guardDirty()) return; run('正在保存字段规则',async () => { const path = await call('SaveConfig',config); if (path) status(`规则已保存：${path}。配置包含表名、列位置和你填写的常量，不含原数据映射。`); }); };
$('load-config').onclick = () => { if (!guardDirty()) return; run('正在导入字段规则',async () => { const loaded = await call('LoadConfig'); if (!loaded) return; const defaults = columns().map(col => col.rule); const imported = new Map(loaded.rules.map(rule => [rule.key, rule])); config = {...loaded,sheets:loaded.sheets || [],rules:defaults.map(rule => ({...(imported.get(rule.key) || rule),confirmed:false}))}; indexRules(); fieldIssue = null; $('preserve-blanks').checked = config.preserveBlanks; $('keep-formulas').checked = config.keepFormulas; refreshRules('规则已导入。请重新确认字段设置和业务约束后再生成。'); }); };
$('close-error').onclick = () => $('error-dialog').close();
window.addEventListener('keydown', event => {
  if (busy) { event.preventDefault(); event.stopImmediatePropagation(); }
}, true);
window.addEventListener('keydown',event => { if (event.ctrlKey && event.key === 's' && step > 1) { event.preventDefault(); $('save-config').click(); } });
