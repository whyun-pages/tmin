import { Call } from '/wails/runtime.js';

const $ = id => document.getElementById(id);
const escapeHTML = value => String(value ?? '').replace(/[&<>"']/g, x => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[x]));
const call = (method, ...args) => Call.ByName(`main.App.${method}`, ...args);
const types = {text:'文本',number:'数值',bool:'布尔',date:'日期',formula:'公式',mixed:'混合',blank:'空列'};
const kinds = {pending:'请选择规则',text:'测试文本',name:'测试姓名',address:'测试地址',phone:'测试电话（000 前缀）',email:'测试邮箱',number:'随机数值',bool:'随机布尔值',enum:'指定枚举',id:'主键（唯一映射）',foreign:'关联主键',date:'随机日期',after:'基于日期生成后置日期',formula:'自定义计算公式',source_formula:'保留并重算原公式',typed:'按单元格原类型生成',blank:'全部置空'};
let book = null, config = null, currentSheet = '', currentKey = '', result = null, activeTab = 'rules', busy = false, dirty = false;

function status(text) { $('status').textContent = text; }
function errorMessage(error) { if (typeof error === 'string') return error; return error?.message || error?.cause?.message || String(error); }
function showError(error) { $('error-text').textContent = errorMessage(error); if (!$('error-dialog').open) $('error-dialog').showModal(); }
async function run(label, action) {
  if (busy) return;
  busy = true; $('busy-text').textContent = label; $('busy').hidden = false;
  try { return await action(); } catch (error) { showError(error); } finally { busy = false; $('busy').hidden = true; }
}
function invalidate() { result = null; $('export').disabled = true; if (activeTab === 'preview') setTab('rules'); }
function ruleFor(key) { return config.rules.find(rule => rule.key === key); }
function selectedSheet() { return book.sheets.find(s => s.name === currentSheet); }
function columns() { return book.sheets.flatMap(s => s.columns); }
function markDirty() { dirty = true; $('editor-feedback').textContent = '有未应用的修改，请先应用字段规则。'; $('editor-feedback').style.color = '#965e12'; invalidate(); }
function guardDirty() { if (dirty) { showError('当前字段有未应用的修改。请先点击“应用字段规则”，再继续操作。'); return false; } return true; }
function loadSession(session) {
  if (!session) return;
  book = session.book; config = session.config; result = null; dirty = false;
  currentSheet = config.sheets[0] || book.sheets[0].name;
  currentKey = book.sheets.find(s => s.name === currentSheet).columns[0]?.key || '';
  $('welcome').hidden = true; $('workspace').hidden = false; $('review-panel').hidden = false;
  $('generate').hidden = false; $('export').hidden = false; $('export').disabled = true;
  $('book-name').textContent = book.name;
  $('preserve-blanks').checked = config.preserveBlanks; $('keep-formulas').checked = config.keepFormulas; $('reviewed').checked = false; config.reviewed = false;
  $('step1').classList.remove('active'); $('step2').classList.add('active'); $('step3').classList.remove('active');
  setTab('rules'); renderSheets(); renderFields(); renderEditor();
  status(`已读取 ${book.sheets.length} 张工作表。仅展示结构；请逐列检查关联、枚举和业务约束。`);
}
function renderSheets() {
  $('sheet-list').innerHTML = book.sheets.map(sheet => `<div class="sheet-item ${sheet.name === currentSheet ? 'current' : ''}" data-sheet="${escapeHTML(sheet.name)}"><input type="checkbox" aria-label="导出 ${escapeHTML(sheet.name)}" ${config.sheets.includes(sheet.name) ? 'checked' : ''}><div tabindex="0" role="button" aria-label="配置 ${escapeHTML(sheet.name)}"><strong>${escapeHTML(sheet.name)}</strong><small>${sheet.rows} 行 · ${sheet.columns.length} 列${sheet.hidden ? ' · 原隐藏表' : ''}</small></div></div>`).join('');
  for (const item of $('sheet-list').children) {
    item.querySelector('input').onchange = event => {
      const name = item.dataset.sheet;
      if (event.target.checked) config.sheets.push(name); else config.sheets = config.sheets.filter(s => s !== name);
      config.reviewed = false; $('reviewed').checked = false; invalidate(); renderFields();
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
  const reviewed = sheet.columns.filter(c => ruleFor(c.key)?.confirmed && ruleFor(c.key).kind !== 'pending').length;
  $('rule-count').textContent = `${reviewed}/${sheet.columns.length}`;
  $('field-rows').innerHTML = sheet.columns.map(col => {
    const rule = ruleFor(col.key); const ok = rule?.confirmed && rule.kind !== 'pending';
    return `<tr data-key="${escapeHTML(col.key)}" tabindex="0" aria-label="设置 ${escapeHTML(col.name)}" class="${col.key === currentKey ? 'selected' : ''}"><td><div class="field-name"><span class="column-letter">${escapeHTML(col.letter)}</span><strong>${escapeHTML(col.name)}</strong></div></td><td><span class="type-tag">${types[col.type] || col.type}</span></td><td>${escapeHTML(kinds[rule?.kind] || '尚未配置')}</td><td><span class="${ok ? 'state-ok' : 'state-pending'}">${ok ? '已确认' : '待确认'}</span></td></tr>`;
  }).join('');
  for (const row of $('field-rows').children) {
    const select = () => { if (row.dataset.key === currentKey) return; if (!guardDirty()) return; currentKey = row.dataset.key; renderFields(); renderEditor(); };
    row.onclick = select; row.onkeydown = event => { if (event.key === 'Enter') select(); };
  }
}
function renderEditor() {
  const col = columns().find(c => c.key === currentKey);
  $('rule-form').hidden = !col; $('editor-empty').hidden = !!col; dirty = false;
  if (!col) return;
  const rule = ruleFor(col.key);
  $('editor-name').textContent = col.name; $('editor-letter').textContent = `${col.letter} 列`;
  $('editor-meta').textContent = `${types[col.type]} · ${col.nonEmpty} 个非空值${col.formulaCount ? ` · ${col.formulaCount} 个原公式` : ''}`;
  $('rule-kind').innerHTML = Object.entries(kinds).map(([value,label]) => `<option value="${value}" ${rule.kind === value ? 'selected' : ''}>${label}</option>`).join('');
  $('rule-confirmed').checked = rule.confirmed; $('editor-feedback').textContent = ''; renderOptions(rule);
}
function input(id,label,value,type='text',extra='') { return `<label for="${id}">${label}</label><input id="${id}" type="${type}" value="${escapeHTML(value)}" ${extra}>`; }
function refs(rule, predicate) {
  const options = columns().filter(col => col.key !== currentKey && config.sheets.includes(col.sheet) && predicate(col));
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
    case 'blank': html = '<p class="hint">数据区域全部置空，表头保留。</p>'; break;
  }
  $('rule-options').innerHTML = html;
  for (const field of $('rule-options').querySelectorAll('input,select,textarea')) field.addEventListener('input',markDirty);
}
function readDraft() {
  const rule = {...ruleFor(currentKey),kind:$('rule-kind').value,confirmed:$('rule-confirmed').checked};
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
  $('preview-summary').textContent = `已生成 ${result.sheets} 张表、${result.cells} 个非空测试值。${result.relationCount} 个关联已匹配，${result.formulaCount} 个公式已重新计算。`;
  $('preview-table').innerHTML = `<thead><tr>${sheet.headers.map(h => `<th>${escapeHTML(h)}</th>`).join('')}</tr></thead><tbody>${sheet.rows.map(row => `<tr>${row.map(v => `<td ${v == null ? 'class="empty-value"' : ''}>${v == null ? '空值' : escapeHTML(v)}</td>`).join('')}</tr>`).join('')}</tbody>`;
}

$('open-first').onclick = $('open-another').onclick = () => { if (!guardDirty()) return; const row = Number($('header-row').value); if (!Number.isInteger(row) || row < 1 || row > 100) return showError('表头行必须为 1 到 100 的整数。'); run('正在读取工作簿',async () => loadSession(await call('OpenWorkbook',row))); };
$('demo-first').onclick = $('demo-again').onclick = () => { if (!guardDirty()) return; run('正在打开虚构演示',async () => loadSession(await call('LoadDemo'))); };
$('rule-kind').onchange = () => { const rule = {...ruleFor(currentKey),kind:$('rule-kind').value}; $('rule-confirmed').checked = false; renderOptions(rule); markDirty(); };
$('rule-confirmed').onchange = markDirty;
$('rule-form').onsubmit = event => { event.preventDefault(); const rule = readDraft(); if (rule.kind === 'pending') return showError('请先选择替换方式。'); if ([rule.min,rule.max,rule.decimals].some(n => !Number.isFinite(n))) return showError('请填写有效的数值参数。'); config.rules = config.rules.map(r => r.key === currentKey ? rule : r); dirty = false; config.reviewed = false; $('reviewed').checked = false; invalidate(); renderFields(); $('editor-feedback').style.color = '#286546'; $('editor-feedback').textContent = '字段规则已应用。'; status('规则已更新，请检查其他字段，然后重新生成预览。'); };
$('confirm-suggested').onclick = () => { if (!guardDirty()) return; const safe = ['text','name','address','phone','email','number','bool','typed','blank']; let count = 0; for (const col of selectedSheet().columns) { const rule = ruleFor(col.key); if (safe.includes(rule.kind) && !rule.confirmed) { rule.confirmed = true; count++; } } config.reviewed = false; $('reviewed').checked = false; invalidate(); renderFields(); renderEditor(); status(`已确认 ${count} 个普通字段建议。主键、关联、日期、枚举及公式仍需逐列检查。`); };
$('tab-rules').onclick = () => { if (guardDirty()) setTab('rules'); }; $('tab-preview').onclick = () => { if (guardDirty()) setTab('preview'); };
for (const [id,key] of [['preserve-blanks','preserveBlanks'],['keep-formulas','keepFormulas'],['reviewed','reviewed']]) $(id).onchange = () => { config[key] = $(id).checked; invalidate(); };
$('generate').onclick = () => {
  if (!guardDirty()) return;
  if (!config.reviewed) { showError('请先勾选下方交付确认，检查表名、列名和业务约束。'); return; }
  run('正在生成并校验测试数据',async () => { result = await call('Generate',config); $('export').disabled = false; $('step2').classList.remove('active'); $('step3').classList.add('active'); setTab('preview'); status('校验完成。请查看各工作表的生成预览，再导出 Excel。'); });
};
$('export').onclick = () => run('正在保存测试数据',async () => { const path = await call('Export',config); if (path) status(`已保存：${path}`); });
$('save-config').onclick = () => { if (!guardDirty()) return; run('正在保存字段规则',async () => { const path = await call('SaveConfig',config); if (path) status(`规则已保存：${path}。配置包含表名、列位置和你填写的常量，不含原数据映射。`); }); };
$('load-config').onclick = () => { if (!guardDirty()) return; run('正在导入字段规则',async () => { const loaded = await call('LoadConfig'); if (!loaded) return; const defaults = columns().map(col => col.rule); config = {...loaded,rules:defaults.map(rule => loaded.rules.find(r => r.key === rule.key) || rule)}; $('preserve-blanks').checked = config.preserveBlanks; $('keep-formulas').checked = config.keepFormulas; $('reviewed').checked = false; invalidate(); renderSheets(); renderFields(); renderEditor(); status('规则已导入。请重新确认字段设置和业务约束后再生成。'); }); };
$('close-error').onclick = () => $('error-dialog').close();
window.addEventListener('keydown',event => { if (event.ctrlKey && event.key === 's' && book) { event.preventDefault(); $('save-config').click(); } });
