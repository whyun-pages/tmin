import { Call } from '/wails/runtime.js';

const $ = id => document.getElementById(id);
const escapeHTML = value => String(value ?? '').replace(/[&<>"']/g, x => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[x]));
const call = (method, ...args) => Call.ByName(`main.App.${method}`, ...args);
const types = {text:'文本',number:'数值',bool:'布尔',date:'日期',formula:'公式',mixed:'混合',blank:'空列'};
const kinds = {pending:'请选择规则',text:'测试文本',name:'测试姓名',address:'测试地址',phone:'测试电话（000 前缀）',email:'测试邮箱',number:'随机数值',bool:'随机布尔值',enum:'指定枚举',id:'主键（唯一映射）',foreign:'关联主键',date:'随机日期',after:'基于日期生成后置日期',formula:'自定义计算公式',source_formula:'保留并重算原公式',typed:'按单元格原类型生成',keep:'原样保留列值',blank:'全部置空'};
const kindGroups = [
  ['文本与个人信息', ['text','name','address','phone','email']],
  ['数值与日期', ['number','bool','enum','date','after','typed']],
  ['主键与关联', ['id','foreign']],
  ['公式', ['formula','source_formula']],
  ['保留与置空', ['keep','blank']],
];
// Kinds that need no extra parameters, so they can be set on many fields at once.
const batchKinds = ['text','name','address','phone','email','bool','typed','keep','blank'];
// Kinds the confirm-suggestions buttons may confirm without further input.
const suggestedKinds = ['text','name','address','phone','email','number','bool','typed','blank'];
// Kinds whose values do not depend on other fields; only these get live samples.
const sampledKinds = new Set(['text','name','address','phone','email','bool','number','enum','date','typed','id']);

let book = null, config = null, demo = false, currentSheet = '', currentKey = '', result = null;
let activeTab = 'rules', busy = false, dirty = false, step = 1;
let fieldIssue = null, rulesByKey = new Map(), selectedKeys = new Set();
let savedSnapshot = '', reviewSignature = '', lastExport = '', sampleTimer = 0, sampleRequest = 0;

/* ---------- basic helpers ---------- */

function status(text) { $('status').textContent = text; }
function errorMessage(error) { if (typeof error === 'string') return error; return error?.message || error?.cause?.message || String(error); }
function showError(error) { $('error-text').textContent = errorMessage(error); if (!$('error-dialog').open) $('error-dialog').showModal(); }
async function run(label, action) {
  if (busy) return;
  busy = true;
  // Block input immediately, but only show the card for slow operations to avoid flashing.
  $('busy-text').textContent = label; $('busy').classList.remove('visible'); $('busy').hidden = false;
  const timer = setTimeout(() => $('busy').classList.add('visible'), 300);
  try { return await action(); } catch (error) { showError(error); } finally { clearTimeout(timer); busy = false; $('busy').hidden = true; }
}
function choose(title, message, buttons) {
  const dialog = $('choice-dialog');
  $('choice-title').textContent = title; $('choice-text').textContent = message;
  return new Promise(resolve => {
    const done = id => { dialog.oncancel = null; dialog.close(); resolve(id); };
    $('choice-actions').replaceChildren(...buttons.map(button => {
      const element = document.createElement('button');
      element.type = 'button'; element.className = button.style || 'secondary'; element.textContent = button.label;
      element.onclick = () => done(button.id);
      return element;
    }));
    dialog.oncancel = event => { event.preventDefault(); done(buttons[buttons.length - 1].id); };
    dialog.showModal();
    $('choice-actions').firstChild.focus();
  });
}
function indexRules() { rulesByKey = new Map(config.rules.map(rule => [rule.key, rule])); }
function ruleFor(key) { return rulesByKey.get(key); }
function setRule(rule) { config.rules = config.rules.map(existing => existing.key === rule.key ? rule : existing); rulesByKey.set(rule.key, rule); }
function selectedSheet() { return book.sheets.find(s => s.name === currentSheet); }
function columns() { return book.sheets.flatMap(s => s.columns); }
function currentColumn() { return columns().find(c => c.key === currentKey); }
function columnLabel(col) { return `${col.sheet} / ${col.name} [${col.letter}]`; }
function editorError(message) { $('editor-error').textContent = message; }
function syncOptions() { $('preserve-blanks').checked = config.preserveBlanks; $('keep-formulas').checked = config.keepFormulas; $('reviewed').checked = config.reviewed; }
function readHeaderRow(id) {
  const row = Number($(id).value);
  if (!Number.isInteger(row) || row < 1 || row > 100) { showError('表头行必须为 1 到 100 的整数。'); return 0; }
  return row;
}

/* ---------- unsaved rules and delivery review ---------- */

// Confirmation flags are not part of saved rules (imports always reset them), so ignore them here.
function snapshot() {
  return JSON.stringify({sheets: config.sheets, preserveBlanks: config.preserveBlanks, keepFormulas: config.keepFormulas, rules: config.rules.map(({confirmed, ...rule}) => rule)});
}
function hasUnsavedRules() { return !!config && !demo && (dirty || snapshot() !== savedSnapshot); }
// Everything the delivery checkbox attests to: exported sheets, blank positions, original values and typed constants.
function reviewScope() {
  const originals = [], constants = [];
  for (const rule of config.rules) {
    if (rule.kind === 'keep' || rule.kind === 'source_formula') originals.push(`${rule.key}:${rule.kind}`);
    if (rule.kind === 'enum') constants.push([rule.key, rule.valueType, rule.values]);
    if (rule.kind === 'formula') constants.push([rule.key, rule.expression]);
    if (rule.kind === 'text' || rule.kind === 'id') constants.push([rule.key, rule.prefix]);
  }
  return JSON.stringify([[...config.sheets].sort(), config.preserveBlanks, config.keepFormulas, originals.sort(), constants]);
}
function setReviewed(value) { config.reviewed = value; $('reviewed').checked = value; reviewSignature = value ? reviewScope() : ''; }
function checkReviewScope() {
  if (!config.reviewed || reviewScope() === reviewSignature) return '';
  setReviewed(false);
  return ' 交付内容有变化，请重新勾选交付确认。';
}
async function saveConfig() {
  const path = await run('正在保存字段规则', () => call('SaveConfig', config));
  if (!path) return false;
  savedSnapshot = snapshot();
  status(`规则已保存：${path}。配置包含表名、列位置和你填写的常量，不含原数据映射。`);
  return true;
}
async function confirmLeaveWorkbook(action) {
  if (!hasUnsavedRules()) return true;
  const draft = dirty ? '当前字段还有未应用的修改，保存时不包含这部分。' : '';
  const choice = await choose('当前规则尚未保存', `「${book.name}」的字段规则有未保存的修改。${action}后，这些规则将被替换。${draft}`, [
    {id: 'save', label: '保存规则后继续', style: 'primary'},
    {id: 'discard', label: '不保存，继续', style: 'secondary'},
    {id: 'cancel', label: '取消', style: 'text-button'},
  ]);
  if (choice === 'cancel') return false;
  if (choice === 'save') return saveConfig();
  return true;
}
async function guardDirty() {
  if (!dirty) return true;
  const col = currentColumn();
  const choice = await choose('当前字段有未应用的修改', `「${columnLabel(col)}」的修改尚未应用。`, [
    {id: 'apply', label: '应用并确认', style: 'primary'},
    {id: 'discard', label: '放弃修改', style: 'secondary'},
    {id: 'stay', label: '留在此处', style: 'text-button'},
  ]);
  if (choice === 'apply') return applyRule(true);
  if (choice === 'discard') { renderEditor(); updateActions(); return true; }
  $('rule-kind').focus();
  return false;
}

/* ---------- state and actions ---------- */

function fieldState({key, covered}) {
  if (covered) return ['— 被合并覆盖', 'covered'];
  if (fieldIssue?.key === key) return ['✕ 校验失败', 'error'];
  const rule = ruleFor(key);
  if (!rule || rule.kind === 'pending') return ['○ 待配置', 'pending'];
  return rule.confirmed ? ['✓ 已确认', 'ok'] : ['◐ 待确认', 'pending'];
}
const isDone = col => ['ok', 'covered'].includes(fieldState(col)[1]);
function pendingColumns() {
  return book.sheets.flatMap(sheet => config.sheets.includes(sheet.name) ? sheet.columns.filter(col => !isDone(col)) : []);
}
function blocker() {
  if (!config.sheets.length) return {text: '请选择要导出的工作表'};
  if (dirty) return {text: '当前字段有未应用的修改', action: 'dirty'};
  const pending = pendingColumns().length;
  if (pending) return {text: `还剩 ${pending} 处待处理`, action: 'pending'};
  if (!config.reviewed) return {text: '字段规则已确认，还需勾选下方的交付确认', action: 'review'};
  return null;
}
function updateActions() {
  if (!config) return;
  const block = blocker();
  const pending = pendingColumns().length > 0;
  $('pending-count').textContent = block ? block.text : '可以生成预览';
  $('pending-count').classList.toggle('ready', !block);
  $('next-pending').disabled = !pending;
  $('next-pending').classList.toggle('primary', pending);
  $('next-pending').classList.toggle('secondary', !pending);
  const blocked = !!block && !result;
  $('generate').textContent = result ? '查看预览' : '生成并校验预览';
  $('generate').setAttribute('aria-disabled', String(blocked));
  $('generate').classList.toggle('blocked', blocked);
  $('generate').classList.toggle('primary', !blocked);
  $('generate').classList.toggle('secondary', blocked);
  $('generate').title = blocked ? block.text : '';
}
function invalidate() {
  result = null;
  lastExport = '';
  setStep(2);
}
function refreshRules(message) {
  invalidate();
  const extra = checkReviewScope();
  renderSheets(); renderFields(); renderEditor(); renderReviewSummary(); updateActions();
  status(message + extra);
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
  $('reveal-export').hidden = step !== 3 || !lastExport;
  if (step > 1) {
    setTab(step === 3 ? 'preview' : 'rules');
    updateActions();
  }
}
function loadSession(session, previous) {
  if (!session) return 0;
  const previousUnsaved = previous && hasUnsavedRules();
  book = session.book; demo = !!session.demo; config = session.config; config.sheets ||= [];
  let carried = 0;
  if (previous) {
    // Re-reading with another header row keeps the rules the user changed, unconfirmed.
    // Untouched suggestions are replaced by the new suggestions for the new header.
    const plain = ({confirmed, ...rule}) => JSON.stringify(rule);
    const suggested = new Map(previous.book.sheets.flatMap(sheet => sheet.columns).map(col => [col.key, plain(col.rule)]));
    const old = new Map(previous.config.rules.map(rule => [rule.key, rule]));
    const usable = new Set(columns().filter(col => !col.covered).map(col => col.key));
    config.rules = config.rules.map(rule => {
      const kept = old.get(rule.key);
      if (!kept || kept.kind === 'pending' || !usable.has(rule.key) || plain(kept) === suggested.get(rule.key)) return rule;
      carried++;
      return {...kept, confirmed: false};
    });
    const names = new Set(book.sheets.map(sheet => sheet.name));
    config.sheets = previous.config.sheets.filter(name => names.has(name));
    config.preserveBlanks = previous.config.preserveBlanks; config.keepFormulas = previous.config.keepFormulas;
  }
  indexRules(); result = null; fieldIssue = null; dirty = false; lastExport = ''; selectedKeys.clear();
  savedSnapshot = previousUnsaved ? '' : snapshot();
  currentSheet = config.sheets[0] || book.sheets[0].name;
  currentKey = selectedSheet().columns[0]?.key || '';
  $('book-name').textContent = book.name;
  $('header-row').value = $('workspace-header-row').value = book.headerRow;
  $('reload-header').hidden = demo;
  $('header-hint').textContent = demo ? '虚构演示固定使用第 1 行表头；点击“更换”时按此行读取新文件。' : '修改后点击“重新读取”，无需重新选择文件。';
  setReviewed(false); syncOptions();
  setStep(2); renderSheets(); renderFields(); renderEditor(); renderReviewSummary(); updateActions();
  return carried;
}

/* ---------- rendering ---------- */

function renderSheets() {
  $('sheet-list').innerHTML = book.sheets.map(sheet => {
    const included = config.sheets.includes(sheet.name);
    const pending = included ? sheet.columns.filter(col => !isDone(col)).length : 0;
    return `<div class="sheet-item ${sheet.name === currentSheet ? 'current' : ''}" data-sheet="${escapeHTML(sheet.name)}"><input type="checkbox" aria-label="导出 ${escapeHTML(sheet.name)}" ${included ? 'checked' : ''}><div tabindex="0" role="button" aria-label="配置 ${escapeHTML(sheet.name)}"><strong>${escapeHTML(sheet.name)}</strong><small>${sheet.rows} 行 · ${sheet.columns.length} 列${sheet.hidden ? ' · 原隐藏表' : ''}</small><small class="sheet-progress ${pending ? 'state-pending' : ''}">${included ? (pending ? pending + ' 列待处理' : '✓ 已完成') : '不导出'}</small></div></div>`;
  }).join('');
  for (const item of $('sheet-list').children) {
    const box = item.querySelector('input');
    box.onchange = async () => {
      const name = item.dataset.sheet, checked = box.checked;
      box.checked = !checked;
      if (!(await guardDirty())) return;
      if (checked && !config.sheets.includes(name)) config.sheets.push(name);
      if (!checked) config.sheets = config.sheets.filter(s => s !== name);
      fieldIssue = null;
      refreshRules('导出范围已更新。');
      [...$('sheet-list').children].find(sheet => sheet.dataset.sheet === name)?.querySelector('input').focus();
    };
    const select = () => showSheet(item.dataset.sheet);
    item.querySelector('div').onclick = select;
    item.querySelector('div').onkeydown = event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); select(); } };
  }
}
async function showSheet(name) {
  if (name === currentSheet) return;
  if (!(await guardDirty())) return;
  currentSheet = name; currentKey = selectedSheet().columns[0]?.key || '';
  renderSheets(); renderFields(); renderEditor();
  if (activeTab === 'preview') renderPreview();
}
function rowFor(key) { return [...$('field-rows').children].find(row => row.dataset.key === key); }
function renderFields() {
  const sheet = selectedSheet();
  $('sheet-title').textContent = sheet.name;
  $('sheet-subtitle').textContent = `${sheet.rows} 条数据 · ${sheet.columns.length} 个字段${config.sheets.includes(sheet.name) ? '' : ' · 当前表不导出'}`;
  const configurable = sheet.columns.filter(col => !col.covered);
  $('rule-count').textContent = `${configurable.filter(isDone).length}/${configurable.length}`;
  $('field-rows').innerHTML = sheet.columns.map(col => {
    const rule = ruleFor(col.key); const [label, state] = fieldState(col);
    const method = col.covered ? '—' : (kinds[rule?.kind] || '尚未配置');
    const original = !col.covered && rule?.kind === 'keep' ? ' <span class="original-tag">原值</span>' : '';
    const pick = col.covered ? '' : `<input type="checkbox" aria-label="选择 ${escapeHTML(col.name)} 用于批量操作" ${selectedKeys.has(col.key) ? 'checked' : ''}>`;
    const classes = [col.key === currentKey ? 'selected' : '', state === 'error' ? 'row-error' : ''].join(' ');
    return `<tr data-key="${escapeHTML(col.key)}" tabindex="0" aria-label="${col.covered ? '查看' : '设置'} ${escapeHTML(col.name)}" class="${classes}"><td class="pick">${pick}</td><td><div class="field-name"><span class="column-letter">${escapeHTML(col.letter)}</span><strong>${escapeHTML(col.name)}</strong></div></td><td><span class="type-tag">${types[col.type] || col.type}</span></td><td>${escapeHTML(method)}${original}</td><td><span class="state-${state}">${label}</span></td></tr>`;
  }).join('');
  for (const row of $('field-rows').children) {
    const pick = row.querySelector('.pick input');
    if (pick) {
      pick.onclick = event => event.stopPropagation();
      pick.onkeydown = event => event.stopPropagation();
      pick.onchange = () => { if (pick.checked) selectedKeys.add(row.dataset.key); else selectedKeys.delete(row.dataset.key); renderBatch(); };
    }
    row.onclick = () => selectField(row.dataset.key, false);
    row.onkeydown = event => {
      if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); selectField(row.dataset.key, true); }
      const sibling = event.key === 'ArrowDown' ? row.nextElementSibling : event.key === 'ArrowUp' ? row.previousElementSibling : null;
      if (sibling) { event.preventDefault(); selectField(sibling.dataset.key, true); }
    };
  }
  renderBatch();
}
async function selectField(key, focus) {
  if (key !== currentKey) {
    if (!(await guardDirty())) return;
    currentKey = key;
    renderFields(); renderEditor();
  }
  if (focus) rowFor(key)?.focus();
}
function focusField(col) {
  currentSheet = col.sheet;
  currentKey = col.key;
  setTab('rules');
  renderSheets(); renderFields(); renderEditor();
  rowFor(col.key)?.focus();
}
function renderBatch() {
  const keys = [...selectedKeys];
  $('batch-bar').hidden = !keys.length;
  $('batch-count').textContent = keys.length;
  const configurable = selectedSheet().columns.filter(col => !col.covered);
  const picked = configurable.filter(col => selectedKeys.has(col.key)).length;
  $('pick-all').checked = picked > 0 && picked === configurable.length;
  $('pick-all').indeterminate = picked > 0 && picked < configurable.length;
  $('pick-all').disabled = !configurable.length;
}
// Returns why a kind cannot (disabled) or cannot yet (note only) be used for a column.
function kindAvailability(kind, col) {
  if (col.formulaCount && ['keep', 'id', 'foreign'].includes(kind)) return {disabled: true, note: '列中含公式'};
  if (kind === 'source_formula' && !col.formulaCount) return {disabled: true, note: '该列没有原公式'};
  if (kind === 'foreign' && !referenceColumns(col, c => ruleFor(c.key)?.kind === 'id').length) return {note: '需先设置主键'};
  if (kind === 'after' && !referenceColumns(col, c => c.sheet === col.sheet && ['date', 'after'].includes(ruleFor(c.key)?.kind)).length) return {note: '需先设置日期字段'};
  return {};
}
function renderEditor() {
  const col = currentColumn();
  const configurable = col && !col.covered;
  clearTimeout(sampleTimer); sampleRequest++;
  $('rule-form').hidden = !configurable; $('editor-empty').hidden = !!configurable; dirty = false;
  $('editor-letter').textContent = col ? `${col.letter} 列` : '';
  if (!configurable) {
    $('editor-empty').textContent = col ? '该列的数据单元格均被合并区域覆盖，无需设置规则。' : '选择左侧字段，设置替换规则。';
    return;
  }
  const rule = ruleFor(col.key);
  $('editor-name').textContent = col.name;
  $('editor-meta').textContent = `${types[col.type]} · ${col.nonEmpty} 个非空值${col.formulaCount ? ` · ${col.formulaCount} 个原公式` : ''}`;
  const option = kind => {
    const {disabled, note} = kindAvailability(kind, col);
    const selected = rule.kind === kind;
    return `<option value="${kind}" ${selected ? 'selected' : ''} ${disabled && !selected ? 'disabled' : ''}>${kinds[kind]}${note ? `（${note}）` : ''}</option>`;
  };
  $('rule-kind').innerHTML = option('pending') + kindGroups.map(([label, list]) => `<optgroup label="${label}">${list.map(option).join('')}</optgroup>`).join('');
  $('editor-feedback').textContent = ''; $('discard-rule').hidden = true;
  editorError(fieldIssue?.key === col.key ? fieldIssue.message : '');
  renderOptions(rule);
}
function input(id, label, value, type = 'text', extra = '') { return `<label for="${id}">${label}</label><input id="${id}" type="${type}" value="${escapeHTML(value)}" ${extra}>`; }
function referenceColumns(col, predicate) {
  return columns().filter(c => !c.covered && c.key !== col.key && config.sheets.includes(c.sheet) && predicate(c));
}
function refs(rule, predicate, missing, candidates) {
  const col = currentColumn();
  const options = referenceColumns(col, predicate);
  if (!options.length) {
    const jumps = candidates.slice(0, 4).map(c => `<button type="button" class="text-button jump" data-key="${escapeHTML(c.key)}">转到 ${escapeHTML(columnLabel(c))}</button>`).join('');
    return `<p class="hint warn">${missing}</p>${jumps ? `<div class="jump-list">${jumps}</div>` : ''}`;
  }
  return `<label for="option-reference">基准字段</label><select id="option-reference"><option value="">请选择</option>${options.map(c => `<option value="${escapeHTML(c.key)}" ${c.key === rule.reference ? 'selected' : ''}>${escapeHTML(columnLabel(c))}</option>`).join('')}</select>`;
}
function renderOptions(rule) {
  const col = currentColumn();
  let html = '';
  switch (rule.kind) {
    case 'pending': html = '<p class="hint">ID 与公式需要明确配置。请选择规则后再确认。</p>'; break;
    case 'text': html = input('option-prefix', '测试文本前缀', rule.prefix) + '<p class="hint">按“前缀_列字母_行号”生成，原文字不复制。</p>'; break;
    case 'number': html = `<div class="pair">${input('option-min', '最小值', rule.min, 'number', 'step="any"')}${input('option-max', '最大值', rule.max, 'number', 'step="any"')}</div>` + input('option-decimals', '小数位', rule.decimals, 'number', 'min="0" max="6"'); break;
    case 'id': html = input('option-prefix', '测试 ID 前缀', rule.prefix || 'TEST') + `<label class="check-line" style="margin-top:16px"><input id="option-numeric" type="checkbox" ${rule.numericId ? 'checked' : ''}><span>使用数值型 ID</span></label><p class="hint">主键必须唯一。跨表引用请选择“关联主键”。数值型 ID 使用新的 12 位编号；文本 ID 包含随机前缀。</p>`; break;
    case 'foreign': {
      const candidates = referenceColumns(col, c => !c.formulaCount && ruleFor(c.key)?.kind !== 'id' && (/id$|编号|代码|code/i.test(c.name) || ruleFor(c.key)?.kind === 'pending'));
      html = refs(rule, c => ruleFor(c.key)?.kind === 'id', '还没有可选的主键。请先把被引用的列设为“主键（唯一映射）”，再回到这里选择。', candidates) + '<p class="hint">根据原值查找目标主键，再使用相同的虚构 ID。找不到关联时停止导出。原字段与目标主键的类型需一致。</p>';
      break;
    }
    case 'enum': html = `<label for="option-value-type">枚举数据类型</label><select id="option-value-type">${[['text','文本'],['number','数值'],['bool','布尔']].map(([value, label]) => `<option value="${value}" ${(rule.valueType || 'text') === value ? 'selected' : ''}>${label}</option>`).join('')}</select><label for="option-values">可交付的枚举值，每行一个</label><textarea id="option-values" rows="6">${escapeHTML((rule.values || []).join('\n'))}</textarea><p class="hint">原列有 ${col.distinct ?? 0} 个不同取值（不显示具体内容），当前已填写 <strong id="enum-count">${(rule.values || []).length}</strong> 个。循环生成各类别，不保留原类别占比。布尔值填写 true / false。请填写允许下游看到的业务枚举。</p>`; break;
    case 'date': html = input('option-start', '开始日期', rule.start, 'date') + input('option-end', '结束日期', rule.end, 'date'); break;
    case 'after': {
      const candidates = referenceColumns(col, c => c.sheet === col.sheet && c.type === 'date');
      html = refs(rule, c => c.sheet === col.sheet && ['date', 'after'].includes(ruleFor(c.key)?.kind), '本表还没有设为“随机日期”的字段。请先设置同一行的基准日期。', candidates) + `<div class="pair">${input('option-min', '最少间隔天数', rule.min, 'number', 'min="0" step="1"')}${input('option-max', '最多间隔天数', rule.max, 'number', 'min="0" step="1"')}</div><p class="hint">在同一行的基准日期之后生成，允许 0 天。不保留原始日期间隔。</p>`;
      break;
    }
    case 'formula': html = `<label for="option-expression">新的 Excel 公式</label><textarea id="option-expression" rows="4" spellcheck="false">${escapeHTML(rule.expression)}</textarea><p class="hint">用 {列字母} 引用同一行。例如 ROUND({C}*{D},2)。列字母以原表为准。可用 SUM、ROUND、IF、MIN、MAX 等常用函数。先在本机重算校验，失败时停止导出。</p>`; break;
    case 'source_formula': html = '<p class="hint">该列原公式将保留，并使用虚构值重新计算。请检查本地原文件中的全部公式和数字常量。含文本常量、外部链接、结构化引用及未支持函数的公式会被拒绝。</p>' + `<pre class="formula-sample">${escapeHTML((col.formulaSamples || []).join('\n'))}</pre><p class="hint">上方最多展示 3 个公式样例，不代表该列全部公式。</p>`; break;
    case 'name': html = '<p class="hint">生成“测试人员000001”等明确的虚构姓名，不依赖姓名识别模型。</p>'; break;
    case 'address': html = '<p class="hint">生成“测试市测试区测试路…”地址。此格式便于开发，不能用于真实行政区划校验。</p>'; break;
    case 'phone': html = '<p class="hint">生成 11 位、000 开头的测试号码。不会生成可拨打的正常手机号；真实手机号校验逻辑需要另备测试用例。</p>'; break;
    case 'email': html = '<p class="hint">生成 test000001@example.invalid，保留邮箱结构。</p>'; break;
    case 'bool': html = '<p class="hint">独立生成 true / false，可能与原布尔值偶然相同。不保留原比例或与状态的关联。</p>'; break;
    case 'typed': html = '<p class="hint">分别生成数值、布尔、日期或文本。混合列中的公式不会复制；若需要计算，请单独配置公式规则。</p>'; break;
    case 'keep': html = '<p class="hint warn">逐行保留该列原值及空值。预览和导出会包含原始数据，请确认这些值允许交付。含公式的列请使用公式规则。</p>'; break;
    case 'blank': html = '<p class="hint">数据区域全部置空，表头保留。</p>'; break;
  }
  $('rule-options').innerHTML = html;
  for (const field of $('rule-options').querySelectorAll('input,select,textarea')) field.addEventListener('input', markDirty);
  if ($('option-values')) $('option-values').addEventListener('input', () => { $('enum-count').textContent = readDraft().values.length; });
  for (const jump of $('rule-options').querySelectorAll('.jump')) jump.onclick = async () => {
    const target = columns().find(c => c.key === jump.dataset.key);
    if (!(await guardDirty())) return;
    focusField(target);
  };
  scheduleSamples();
}
function readDraft() {
  const rule = {...ruleFor(currentKey), kind: $('rule-kind').value, confirmed: false};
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
function scheduleSamples() {
  clearTimeout(sampleTimer);
  const request = ++sampleRequest;
  const box = $('rule-samples');
  box.classList.remove('sample-error');
  const rule = readDraft();
  if (rule.kind === 'pending') { box.textContent = ''; return; }
  if (rule.kind === 'keep') { box.textContent = '原样保留，此处不展示原值。'; return; }
  if (rule.kind === 'blank') { box.textContent = '示例：全部为空'; return; }
  if (!sampledKinds.has(rule.kind)) { box.textContent = '该方式依赖其他字段，生成预览后可查看结果。'; return; }
  box.textContent = '正在生成示例…';
  sampleTimer = setTimeout(async () => {
    let response;
    try { response = await call('SampleRule', config, rule); } catch { response = {samples: []}; }
    if (request !== sampleRequest) return;
    if (response.message) { box.classList.add('sample-error'); box.textContent = response.message; return; }
    if (!response.samples?.length) { box.textContent = '该列没有可生成示例的非空单元格。'; return; }
    const label = document.createElement('span'); label.textContent = '示例';
    box.replaceChildren(label, ...response.samples.map(sample => { const chip = document.createElement('code'); chip.textContent = sample; return chip; }));
  }, 350);
}
function markDirty() {
  dirty = true;
  $('discard-rule').hidden = false;
  $('editor-feedback').textContent = '有未应用的修改。';
  editorError('');
  updateActions();
  scheduleSamples();
}
async function applyRule(confirmed) {
  const rule = readDraft();
  rule.confirmed = confirmed;
  const valid = await run('正在检查字段规则', async () => {
    const message = await call('ValidateRule', config, rule);
    if (message) editorError(message);
    return !message;
  });
  if (!valid) return false;
  setRule(rule);
  dirty = false;
  if (fieldIssue?.key === rule.key) fieldIssue = null;
  refreshRules(confirmed ? '字段规则已确认。' : '字段规则已应用，等待确认。');
  return true;
}
function setTab(tab) {
  activeTab = tab; $('rules-view').hidden = tab !== 'rules'; $('preview-view').hidden = tab !== 'preview';
  $('tab-rules').classList.toggle('selected', tab === 'rules'); $('tab-preview').classList.toggle('selected', tab === 'preview');
  $('tab-rules').setAttribute('aria-selected', String(tab === 'rules')); $('tab-preview').setAttribute('aria-selected', String(tab === 'preview'));
  if (tab === 'preview') renderPreview();
}
function originalColumns(sheets = config.sheets) {
  return columns().filter(col => sheets.includes(col.sheet) && !col.covered && ruleFor(col.key)?.kind === 'keep');
}
function renderReviewSummary() {
  const keep = originalColumns();
  const formulas = columns().filter(col => config.sheets.includes(col.sheet) && ruleFor(col.key)?.kind === 'source_formula');
  const parts = [];
  if (keep.length) parts.push(`包含原始数据的列：${keep.map(columnLabel).join('、')}`);
  if (formulas.length) parts.push(`保留原公式常量的列：${formulas.map(columnLabel).join('、')}`);
  $('review-summary').textContent = parts.join('。');
  $('review-summary').hidden = !parts.length;
}
function renderPreview() {
  $('preview-sheets').replaceChildren();
  if (!result) { $('preview-summary').textContent = '尚未生成预览。确认规则后，点击“生成并校验预览”。'; $('preview-table').replaceChildren(); return; }
  for (const preview of result.preview) {
    const tab = document.createElement('button');
    tab.type = 'button'; tab.setAttribute('role', 'tab'); tab.textContent = preview.name;
    tab.className = preview.name === currentSheet ? 'selected' : '';
    tab.setAttribute('aria-selected', String(preview.name === currentSheet));
    tab.onclick = () => showSheet(preview.name);
    $('preview-sheets').append(tab);
  }
  const sheet = result.preview.find(s => s.name === currentSheet);
  if (!sheet) { $('preview-summary').textContent = '当前工作表未选中，不包含在本次生成结果中。'; $('preview-table').replaceChildren(); return; }
  const keepCount = originalColumns(result.preview.map(s => s.name)).length;
  $('preview-summary').textContent = `已生成 ${result.sheets} 张表、${result.cells} 个非空值。${result.relationCount} 个关联已匹配，${result.formulaCount} 个公式已重新计算。${keepCount ? `其中 ${keepCount} 列原样保留原始数据，已在表头标出。` : ''}`;
  const sourceColumns = book.sheets.find(s => s.name === sheet.name).columns;
  const original = new Set(sourceColumns.map((col, i) => !col.covered && ruleFor(col.key)?.kind === 'keep' ? i : -1).filter(i => i >= 0));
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
    const classes = [value == null ? 'empty-value' : '', original.has(col) ? 'original-col' : ''].filter(Boolean).join(' ');
    const tag2 = tag === 'th' && original.has(col) ? ' <span class="original-tag">原值</span>' : '';
    return `<${tag}${span}${classes ? ` class="${classes}"` : ''}>${value == null ? '空值' : escapeHTML(value)}${tag2}</${tag}>`;
  }).join('');
  $('preview-table').innerHTML = `<thead><tr>${renderRow(sheet.headers, -1, 'th')}</tr></thead><tbody>${sheet.rows.map((row, i) => `<tr>${renderRow(row, i, 'td')}</tr>`).join('')}</tbody>`;
}

/* ---------- event handlers ---------- */

async function openWorkbook(row) {
  if (!row || !(await confirmLeaveWorkbook('打开新的工作簿'))) return;
  run('正在读取工作簿', async () => {
    const session = await call('OpenWorkbook', row);
    if (!session) return;
    loadSession(session);
    status(`已读取 ${book.sheets.length} 张工作表。仅展示结构；请逐列检查关联、枚举和业务约束。`);
  });
}
async function openDemo() {
  if (!(await confirmLeaveWorkbook('打开虚构演示'))) return;
  run('正在打开虚构演示', async () => {
    loadSession(await call('LoadDemo'));
    status('已打开虚构演示。可以直接生成预览，查看关联与公式。');
  });
}
$('open-first').onclick = () => openWorkbook(readHeaderRow('header-row'));
$('open-another').onclick = () => openWorkbook(readHeaderRow('workspace-header-row'));
$('demo-first').onclick = $('demo-again').onclick = openDemo;
$('reload-header').onclick = async () => {
  const row = readHeaderRow('workspace-header-row');
  if (!row) return;
  if (row === book.headerRow) { status(`当前已使用第 ${row} 行作为表头。`); return; }
  if (!(await guardDirty())) return;
  const previous = {book, config};
  run('正在重新读取工作簿', async () => {
    const carried = loadSession(await call('ReloadWorkbook', row), previous);
    status(`已按第 ${row} 行表头重新读取${carried ? `，沿用 ${carried} 条你修改过的字段规则` : ''}。字段可能已变化，请重新确认。`);
  });
};
$('workspace-header-row').onkeydown = event => { if (event.key === 'Enter') { event.preventDefault(); $('reload-header').click(); } };
$('previous-step').onclick = () => {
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
$('rule-kind').onchange = () => { renderOptions({...ruleFor(currentKey), kind: $('rule-kind').value}); markDirty(); };
$('discard-rule').onclick = () => { renderEditor(); updateActions(); $('rule-kind').focus(); };
$('rule-form').onsubmit = async event => {
  event.preventDefault();
  const confirmed = event.submitter?.id !== 'apply-unconfirmed';
  if (await applyRule(confirmed) && confirmed) (pendingColumns().length ? $('next-pending') : $('reviewed')).focus();
};
$('rule-form').onkeydown = event => {
  if (event.ctrlKey && event.key === 'Enter') { event.preventDefault(); $('rule-form').requestSubmit($('apply-rule')); }
};
async function gotoNextPending() {
  if (!(await guardDirty())) return;
  const pending = new Set(pendingColumns().map(col => col.key));
  const ordered = columns();
  const at = ordered.findIndex(col => col.key === currentKey);
  const target = [...ordered.slice(at + 1), ...ordered.slice(0, at + 1)].find(col => pending.has(col.key));
  if (target) focusField(target);
  else status('没有待处理的字段。');
}
$('next-pending').onclick = gotoNextPending;
async function confirmSuggested(sheetNames, scope) {
  if (!(await guardDirty())) return;
  let count = 0;
  for (const col of columns()) {
    if (col.covered || !sheetNames.includes(col.sheet)) continue;
    const rule = ruleFor(col.key);
    if (suggestedKinds.includes(rule.kind) && !rule.confirmed && fieldIssue?.key !== col.key) { setRule({...rule, confirmed: true}); count++; }
  }
  if (count) refreshRules(`已确认${scope} ${count} 个普通字段建议。`);
  else status(`${scope}没有可批量确认的普通字段建议。`);
}
$('confirm-suggested').onclick = () => confirmSuggested([currentSheet], '当前工作表');
$('confirm-suggested-all').onclick = () => confirmSuggested(config.sheets, '全部导出工作表');
$('batch-kind').innerHTML = batchKinds.map(kind => `<option value="${kind}">${kinds[kind]}</option>`).join('');
$('pick-all').onchange = () => {
  for (const col of selectedSheet().columns) if (!col.covered) { if ($('pick-all').checked) selectedKeys.add(col.key); else selectedKeys.delete(col.key); }
  renderFields();
};
$('batch-clear').onclick = () => { selectedKeys.clear(); renderFields(); };
async function batchUpdate(makeRule, done) {
  if (!(await guardDirty())) return;
  const targets = columns().filter(col => selectedKeys.has(col.key) && !col.covered);
  const failures = [];
  let count = 0;
  await run('正在检查所选字段', async () => {
    for (const col of targets) {
      const rule = makeRule(ruleFor(col.key));
      const message = rule.kind === 'pending' ? `${columnLabel(col)}：请先选择替换方式` : await call('ValidateRule', config, rule);
      if (message) { failures.push(message); continue; }
      setRule(rule);
      selectedKeys.delete(col.key);
      if (fieldIssue?.key === col.key) fieldIssue = null;
      count++;
    }
  });
  refreshRules(done(count) + (failures.length ? ` ${failures.length} 个字段未通过检查，仍保持选中。` : ''));
  if (failures.length) showError(failures.join('\n'));
}
$('batch-apply').onclick = () => {
  const kind = $('batch-kind').value;
  batchUpdate(rule => ({...rule, kind, confirmed: true}), count => `已将 ${count} 个字段设为“${kinds[kind]}”并确认。`);
};
$('batch-confirm').onclick = () => batchUpdate(rule => ({...rule, confirmed: true}), count => `已确认 ${count} 个字段。`);
$('tab-rules').onclick = () => setStep(2);
$('tab-preview').onclick = () => { if (result) setStep(3); else setTab('preview'); };
for (const [id, key] of [['preserve-blanks', 'preserveBlanks'], ['keep-formulas', 'keepFormulas']]) $(id).onchange = async () => {
  const value = $(id).checked;
  $(id).checked = config[key];
  if (!(await guardDirty())) return;
  config[key] = value; $(id).checked = value;
  fieldIssue = null;
  refreshRules('交付选项已更新。');
};
$('reviewed').onchange = () => { setReviewed($('reviewed').checked); invalidate(); };
function explainBlocker(block) {
  status(block.text + '。');
  if (block.action === 'pending') gotoNextPending();
  else if (block.action === 'review') {
    const label = $('reviewed').closest('label');
    label.classList.remove('attention'); void label.offsetWidth; label.classList.add('attention');
    $('reviewed').focus();
  } else if (block.action === 'dirty') guardDirty().then(ok => ok && updateActions());
}
$('generate').onclick = async () => {
  if (result && !dirty) {
    setStep(3);
    status('已打开当前预览。');
    $('tab-preview').focus();
    return;
  }
  const block = blocker();
  if (block) { explainBlocker(block); return; }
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
$('export').onclick = () => run('正在保存测试数据', async () => {
  const path = await call('Export', config);
  if (!path) return;
  lastExport = path;
  $('reveal-export').hidden = false;
  const rows = result.preview.reduce((total, sheet) => total + sheet.totalRows, 0);
  const keepCount = originalColumns(result.preview.map(s => s.name)).length;
  status(`已保存：${path}。共 ${result.sheets} 张表、${rows} 行数据，${result.relationCount} 个关联、${result.formulaCount} 个公式${keepCount ? `，${keepCount} 列原样保留原值` : ''}。`);
});
$('reveal-export').onclick = () => run('正在打开文件夹', () => call('RevealExport'));
$('save-config').onclick = async () => { if (await guardDirty()) saveConfig(); };
$('load-config').onclick = async () => {
  if (!(await guardDirty()) || !(await confirmLeaveWorkbook('导入规则'))) return;
  const loaded = await run('正在导入字段规则', () => call('LoadConfig'));
  if (!loaded) return;
  const imported = new Map(loaded.config.rules.map(rule => [rule.key, rule]));
  const defaults = columns().map(col => col.rule);
  config = {...loaded.config, sheets: loaded.config.sheets || [], rules: defaults.map(rule => ({...(imported.get(rule.key) || rule), confirmed: false}))};
  indexRules(); fieldIssue = null; selectedKeys.clear();
  setReviewed(false); syncOptions();
  savedSnapshot = snapshot();
  refreshRules(`已导入 ${imported.size} 条规则。请重新确认字段设置和业务约束后再生成。`);
  if (loaded.unmatched?.length) {
    await choose('部分规则未导入', `以下 ${loaded.unmatched.length} 项在当前工作簿中找不到，已跳过：\n${loaded.unmatched.join('\n')}`, [{id: 'ok', label: '知道了', style: 'primary'}]);
  }
};
$('close-error').onclick = () => $('error-dialog').close();
window.addEventListener('keydown', event => {
  if (busy) { event.preventDefault(); event.stopImmediatePropagation(); }
}, true);
window.addEventListener('keydown', event => {
  if (document.querySelector('dialog[open]')) return;
  if (event.ctrlKey && event.key === 's' && step > 1) { event.preventDefault(); $('save-config').click(); }
  if (event.key === 'F8' && step === 2) { event.preventDefault(); gotoNextPending(); }
});
