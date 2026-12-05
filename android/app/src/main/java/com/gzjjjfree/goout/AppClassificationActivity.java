package com.gzjjjfree.goout;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.graphics.Color;
import android.graphics.drawable.GradientDrawable;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.Editable;
import android.text.TextWatcher;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.inputmethod.InputMethodManager;
import android.widget.BaseAdapter;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.CompoundButton;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TabHost;
import android.widget.TabWidget;
import android.widget.TextView;
import android.widget.Toast;

import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * 应用分类设置界面（四栏 Tab 布局，纯 Android 原生 View，无 Jetpack 依赖）。
 *
 * <p>四栏结构（手机屏幕小，同一时刻只显示当前栏）：
 * <ol>
 *   <li><b>总览</b>：所有尚未归类的普通应用（系统应用不在此栏）。核心职责是分流：
 *       用户勾选后通过底部操作栏把应用分配到第二栏或第三栏；分配后从本栏移出。</li>
 *   <li><b>可能会进入代理</b>：勾选机制，勾选即进入代理白名单。</li>
 *   <li><b>不可能进入代理</b>：勾选机制。⚠ 语义澄清：本栏名称表达的是"用户判断该应用
 *       不需要/不应该走代理"，但勾选行为与第二栏一致——<b>勾选即进入白名单</b>。
 *       也就是说"勾选"表示"确认放行"，未勾选表示"拦截/不处理"。
 *       更贴切的命名建议：「已确认不走代理（勾选=放行）」或「代理排除清单」。
 *       界面顶部有说明文案避免误解。</li>
 *   <li><b>系统应用</b>：固定归入，默认全部未勾选、不参与代理，用户可按需勾选放行。</li>
 * </ol>
 *
 * <p>白名单语义（统一）：最终生效的代理白名单 = 第二、三、四栏中所有被勾选应用包名的并集。
 * 总览栏的应用永远不进白名单（未分类 = 不处理）。
 *
 * <p>状态同步机制：所有分类/勾选操作都通过 {@link AppClassificationViewModel} 修改
 * {@link AppClassificationStore}（持久化），随后 ViewModel 重算四栏快照并通过
 * {@link AppClassificationViewModel.Listener} 回调本 Activity 刷新全部四栏，
 * 保证"总览栏 = 全部非系统应用 − 已归类应用"的不变量始终成立。
 *
 * <p>交互覆盖：多选与批量分类、全选/反选、长按快捷菜单（移回总览/移入分类）、
 * 顶部搜索框、各栏计数徽标、空状态提示、Snackbar 式撤销（Toast + Undo 按钮）、
 * 从其他三栏移回总览的路径。
 */
public class AppClassificationActivity extends Activity
        implements AppClassificationViewModel.Listener {

    // Tab 索引常量
    private static final int TAB_OVERVIEW = 0;
    private static final int TAB_MAYBE_PROXY = 1;
    private static final int TAB_NEVER_PROXY = 2;
    private static final int TAB_SYSTEM = 3;

    private AppClassificationViewModel viewModel;
    private TabHost tabHost;
    private TabWidget tabWidget;
    private FrameLayout tabContentFrame;

    // 每栏的列表与搜索框
    private ListViewEx[] listViews = new ListViewEx[4];
    private EditText[] searchEdits = new EditText[4];
    private TextView[] countBadges = new TextView[4];
    private LinearLayout[] emptyStates = new LinearLayout[4];
    private AppListAdapter[] adapters = new AppListAdapter[4];

    // 底部操作栏（多选模式）
    private LinearLayout bottomBar;
    private TextView selectionInfo;
    private Button btnMoveToMaybe;
    private Button btnMoveToNever;
    private Button btnMoveToOverview;
    private Button btnSelectAll;
    private Button btnInvertSelect;
    private Button btnApplyWhitelist;

    // Snackbar（简化实现：底部浮层 + Undo 按钮）
    private FrameLayout snackbarContainer;
    private LinearLayout snackbar;
    private TextView snackbarText;
    private Button snackbarUndo;
    private final Handler mainHandler = new Handler(Looper.getMainLooper());
    private Runnable snackbarDismissRunnable;

    // 撤销栈（保存最近一次批量操作的逆操作）
    private interface UndoAction { void undo(); }
    private final List<UndoAction> undoStack = new ArrayList<>();

    private AppClassificationViewModel.AppItem[] lastSnapshot = null;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        viewModel = new AppClassificationViewModel(this);
        viewModel.setListener(this);
        buildUi();
        viewModel.refresh();
    }

    @Override
    protected void onDestroy() {
        super.onDestroy();
        viewModel.setListener(null);
        viewModel.shutdown();
    }

    // ------------------------------------------------------------------
    // UI 构建
    // ------------------------------------------------------------------

    private void buildUi() {
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackgroundColor(Color.parseColor("#F5F5F5"));

        // 顶部标题 + 说明
        TextView title = new TextView(this);
        title.setText("应用代理分类");
        title.setTextSize(TypedValue.COMPLEX_UNIT_SP, 20);
        title.setTypeface(null, android.graphics.Typeface.BOLD);
        title.setPadding(dp(16), dp(12), dp(16), dp(4));
        root.addView(title, lpMatchWrap());

        TextView subtitle = new TextView(this);
        subtitle.setText("勾选 = 进入代理白名单。第三栏「不可能进入代理」指用户判断该应用无需代理，" +
                "但勾选同样表示放行；未勾选 = 不处理。");
        subtitle.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        subtitle.setTextColor(Color.parseColor("#666666"));
        subtitle.setPadding(dp(16), 0, dp(16), dp(8));
        root.addView(subtitle, lpMatchWrap());

        // TabHost（四栏）
        tabHost = new TabHost(this);
        LinearLayout tabHostWrapper = new LinearLayout(this);
        tabHostWrapper.setOrientation(LinearLayout.VERTICAL);
        tabHostWrapper.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        tabHost.setup();
        // TabWidget 默认允许横向滚动（四个 Tab 标签在窄屏上可能超宽）。
        // 这里禁用横向滚动，避免产生不必要的左右滚动条；
        // 标签宽度由 createTabIndicator 中的 weight=1 均分保证。
        TabWidget tw = tabHost.getTabWidget();
        tw.setHorizontalScrollBarEnabled(false);

        // Tab 内容容器
        tabContentFrame = new FrameLayout(this);
        tabContentFrame.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        // 构建四个 Tab
        addTab(TAB_OVERVIEW, "总览", buildOverviewTab());
        addTab(TAB_MAYBE_PROXY, "可能代理", buildCategoryTab(TAB_MAYBE_PROXY));
        addTab(TAB_NEVER_PROXY, "不可能代理", buildCategoryTab(TAB_NEVER_PROXY));
        addTab(TAB_SYSTEM, "系统应用", buildCategoryTab(TAB_SYSTEM));

        tabHostWrapper.addView(tabHost);
        tabHostWrapper.addView(tabContentFrame);
        root.addView(tabHostWrapper, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        // 底部操作栏
        bottomBar = buildBottomBar();
        root.addView(bottomBar, lpMatchWrap());

        // Snackbar 容器（浮在底部操作栏之上）
        snackbarContainer = new FrameLayout(this);
        snackbarContainer.setLayoutParams(new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        snackbar = new LinearLayout(this);
        snackbar.setOrientation(LinearLayout.HORIZONTAL);
        snackbar.setGravity(Gravity.CENTER_VERTICAL);
        snackbar.setBackgroundColor(Color.parseColor("#323232"));
        snackbar.setPadding(dp(16), dp(10), dp(8), dp(10));
        LinearLayout.LayoutParams snackLp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        snackLp.gravity = Gravity.BOTTOM;
        snackbarContainer.addView(snackbar, snackLp);
        snackbarText = new TextView(this);
        snackbarText.setTextColor(Color.WHITE);
        snackbarText.setTextSize(TypedValue.COMPLEX_UNIT_SP, 14);
        snackbarText.setLayoutParams(new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        snackbar.addView(snackbarText);
        snackbarUndo = new Button(this);
        snackbarUndo.setText("撤销");
        snackbarUndo.setBackgroundColor(Color.TRANSPARENT);
        snackbarUndo.setTextColor(Color.parseColor("#BB86FC"));
        snackbarUndo.setVisibility(View.GONE);
        snackbarUndo.setOnClickListener(v -> {
            performUndo();
            dismissSnackbar();
        });
        snackbar.addView(snackbarUndo);

        setContentView(root);
        // 把 snackbar 加到内容层之上（用 FrameLayout 包裹 root）
        FrameLayout contentRoot = new FrameLayout(this);
        contentRoot.addView(root, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        contentRoot.addView(snackbarContainer, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM));
        setContentView(contentRoot);
    }

    private void addTab(int index, String label, View content) {
        TabHost.TabSpec spec = tabHost.newTabSpec("tab" + index)
                .setIndicator(createTabIndicator(label, index))
                .setContent(tab -> content);
        tabHost.addTab(spec);
    }

    /** 自定义 Tab 指示器：标签 + 计数徽标。 */
    private View createTabIndicator(String label, int tabIndex) {
        LinearLayout indicator = new LinearLayout(this);
        indicator.setOrientation(LinearLayout.HORIZONTAL);
        indicator.setGravity(Gravity.CENTER);
        indicator.setPadding(dp(4), dp(8), dp(4), dp(8));
        // 指示器宽度均分 TabWidget，避免标签文字把容器撑宽产生横向滚动。
        indicator.setLayoutParams(new TabWidget.LayoutParams(0,
                ViewGroup.LayoutParams.MATCH_PARENT, 1f));

        TextView text = new TextView(this);
        text.setText(label);
        text.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        text.setSingleLine(true);
        text.setEllipsize(android.text.TextUtils.TruncateAt.END);
        indicator.addView(text, new LinearLayout.LayoutParams(
                0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

        TextView badge = new TextView(this);
        badge.setTextSize(TypedValue.COMPLEX_UNIT_SP, 11);
        badge.setTextColor(Color.WHITE);
        badge.setGravity(Gravity.CENTER);
        GradientDrawable bg = new GradientDrawable();
        bg.setShape(GradientDrawable.RECTANGLE);
        bg.setCornerRadius(dp(9));
        bg.setColor(Color.parseColor("#6200EE"));
        badge.setBackground(bg);
        int padH = dp(6);
        badge.setPadding(padH, 0, padH, 0);
        LinearLayout.LayoutParams badgeLp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, dp(18));
        badgeLp.setMargins(dp(4), 0, 0, 0);
        indicator.addView(badge, badgeLp);

        countBadges[tabIndex] = badge;
        return indicator;
    }

    /** 第一栏：总览（带分流操作提示）。 */
    private View buildOverviewTab() {
        LinearLayout container = new LinearLayout(this);
        container.setOrientation(LinearLayout.VERTICAL);

        container.addView(buildSearchBar(TAB_OVERVIEW));

        // 操作提示
        TextView hint = new TextView(this);
        hint.setText("勾选应用后，用底部按钮分流到「可能代理」或「不可能代理」。未分类的应用不会进入代理。");
        hint.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        hint.setTextColor(Color.parseColor("#888888"));
        hint.setPadding(dp(16), dp(4), dp(16), dp(4));
        container.addView(hint, lpMatchWrap());

        FrameLayout listContainer = new FrameLayout(this);
        listContainer.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        ListViewEx listView = new ListViewEx(this);
        adapters[TAB_OVERVIEW] = new AppListAdapter(this, TAB_OVERVIEW);
        listView.setAdapter(adapters[TAB_OVERVIEW]);
        listView.setOnItemClickListener((parent, view, position, id) ->
                toggleSelection(TAB_OVERVIEW, position));
        listView.setOnItemLongClickListener((parent, view, position, id) -> {
            showLongPressMenu(TAB_OVERVIEW, position);
            return true;
        });
        listViews[TAB_OVERVIEW] = listView;
        listContainer.addView(listView, matchParent());

        emptyStates[TAB_OVERVIEW] = buildEmptyState("暂无未分类应用", "所有普通应用都已完成归类");
        listContainer.addView(emptyStates[TAB_OVERVIEW], matchParent());

        container.addView(listContainer, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));
        return container;
    }

    /** 第二/三/四栏：分类列表（勾选机制）。 */
    private View buildCategoryTab(int tabIndex) {
        LinearLayout container = new LinearLayout(this);
        container.setOrientation(LinearLayout.VERTICAL);

        container.addView(buildSearchBar(tabIndex));

        // 栏内说明
        TextView hint = new TextView(this);
        if (tabIndex == TAB_MAYBE_PROXY) {
            hint.setText("勾选的应用将进入代理白名单（可能走代理）。");
        } else if (tabIndex == TAB_NEVER_PROXY) {
            hint.setText("⚠ 本栏指「用户判断无需代理」的应用。勾选 = 确认放行（进入白名单）；" +
                    "未勾选 = 不处理。命名仅为分类语义，不影响白名单规则。");
        } else {
            hint.setText("系统应用默认不参与代理。勾选可按需放行。");
        }
        hint.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        hint.setTextColor(tabIndex == TAB_NEVER_PROXY ? Color.parseColor("#B26A00") : Color.parseColor("#888888"));
        hint.setPadding(dp(16), dp(4), dp(16), dp(4));
        container.addView(hint, lpMatchWrap());

        FrameLayout listContainer = new FrameLayout(this);
        listContainer.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        ListViewEx listView = new ListViewEx(this);
        adapters[tabIndex] = new AppListAdapter(this, tabIndex);
        listView.setAdapter(adapters[tabIndex]);
        listView.setOnItemClickListener((parent, view, position, id) ->
                toggleChecked(tabIndex, position));
        listView.setOnItemLongClickListener((parent, view, position, id) -> {
            showLongPressMenu(tabIndex, position);
            return true;
        });
        listViews[tabIndex] = listView;
        listContainer.addView(listView, matchParent());

        String emptyTitle = tabIndex == TAB_MAYBE_PROXY ? "暂无应用"
                : tabIndex == TAB_NEVER_PROXY ? "暂无应用" : "暂无系统应用";
        String emptyDesc = tabIndex == TAB_SYSTEM ? "未检测到系统应用" : "从总览栏分流应用到这里";
        emptyStates[tabIndex] = buildEmptyState(emptyTitle, emptyDesc);
        listContainer.addView(emptyStates[tabIndex], matchParent());

        container.addView(listContainer, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));
        return container;
    }

    private View buildSearchBar(int tabIndex) {
        LinearLayout bar = new LinearLayout(this);
        bar.setOrientation(LinearLayout.HORIZONTAL);
        bar.setGravity(Gravity.CENTER_VERTICAL);
        bar.setPadding(dp(12), dp(8), dp(12), dp(4));

        EditText edit = new EditText(this);
        edit.setHint("搜索应用名或包名...");
        edit.setTextSize(TypedValue.COMPLEX_UNIT_SP, 14);
        edit.setSingleLine(true);
        edit.setPadding(dp(12), dp(8), dp(12), dp(8));
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(20));
        bg.setColor(Color.WHITE);
        bg.setStroke(dp(1), Color.parseColor("#DDDDDD"));
        edit.setBackground(bg);
        edit.setLayoutParams(new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

        final int tabIndexFinal = tabIndex;
        edit.addTextChangedListener(new TextWatcher() {
            @Override public void beforeTextChanged(CharSequence s, int start, int count, int after) {}
            @Override public void onTextChanged(CharSequence s, int start, int before, int count) {}
            @Override public void afterTextChanged(Editable s) {
                // 搜索只作用于当前栏：把搜索词同步给 ViewModel（按当前 Tab 过滤）
                viewModel.setSearchQueryForTab(tabIndexFinal, s.toString());
            }
        });
        searchEdits[tabIndex] = edit;
        bar.addView(edit);
        return bar;
    }

    private LinearLayout buildEmptyState(String title, String desc) {
        LinearLayout empty = new LinearLayout(this);
        empty.setOrientation(LinearLayout.VERTICAL);
        empty.setGravity(Gravity.CENTER);
        empty.setVisibility(View.GONE);

        TextView t = new TextView(this);
        t.setText(title);
        t.setTextSize(TypedValue.COMPLEX_UNIT_SP, 16);
        t.setTextColor(Color.parseColor("#999999"));
        empty.addView(t);

        TextView d = new TextView(this);
        d.setText(desc);
        d.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        d.setTextColor(Color.parseColor("#BBBBBB"));
        d.setPadding(0, dp(4), 0, 0);
        empty.addView(d);

        return empty;
    }

    /** 底部操作栏：多选信息 + 批量操作按钮。 */
    private LinearLayout buildBottomBar() {
        LinearLayout bar = new LinearLayout(this);
        bar.setOrientation(LinearLayout.VERTICAL);
        bar.setBackgroundColor(Color.WHITE);
        bar.setElevation(dp(4));

        // 第一行：选择信息 + 全选/反选
        LinearLayout row1 = new LinearLayout(this);
        row1.setOrientation(LinearLayout.HORIZONTAL);
        row1.setGravity(Gravity.CENTER_VERTICAL);
        row1.setPadding(dp(12), dp(6), dp(12), dp(2));

        selectionInfo = new TextView(this);
        selectionInfo.setText("未选择应用");
        selectionInfo.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        selectionInfo.setTextColor(Color.parseColor("#666666"));
        selectionInfo.setLayoutParams(new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        // 选择信息可能包含长包名列表：单行省略号截断，禁止撑宽底部操作栏。
        selectionInfo.setSingleLine(true);
        selectionInfo.setEllipsize(android.text.TextUtils.TruncateAt.END);
        row1.addView(selectionInfo);

        btnSelectAll = makeSmallButton("全选");
        btnSelectAll.setOnClickListener(v -> onToggleSelectAll(true));
        row1.addView(btnSelectAll);

        btnInvertSelect = makeSmallButton("反选");
        btnInvertSelect.setOnClickListener(v -> onToggleSelectAll(false));
        row1.addView(btnInvertSelect);

        bar.addView(row1, lpMatchWrap());

        // 第二行：分流操作按钮
        LinearLayout row2 = new LinearLayout(this);
        row2.setOrientation(LinearLayout.HORIZONTAL);
        row2.setPadding(dp(12), dp(2), dp(12), dp(8));

        btnMoveToMaybe = makeActionButton("→ 可能代理", Color.parseColor("#6200EE"));
        btnMoveToMaybe.setOnClickListener(v -> onMoveSelection(AppClassificationStore.Category.MAYBE_PROXY));
        row2.addView(btnMoveToMaybe, actionBtnLp());

        btnMoveToNever = makeActionButton("→ 不可能代理", Color.parseColor("#B26A00"));
        btnMoveToNever.setOnClickListener(v -> onMoveSelection(AppClassificationStore.Category.NEVER_PROXY));
        row2.addView(btnMoveToNever, actionBtnLp());

        btnMoveToOverview = makeActionButton("← 移回总览", Color.parseColor("#757575"));
        btnMoveToOverview.setOnClickListener(v -> onMoveSelection(AppClassificationStore.Category.UNCLASSIFIED));
        row2.addView(btnMoveToOverview, actionBtnLp());

        btnApplyWhitelist = makeActionButton("应用白名单", Color.parseColor("#00897B"));
        btnApplyWhitelist.setOnClickListener(v -> onApplyWhitelist());
        row2.addView(btnApplyWhitelist, actionBtnLp());

        bar.addView(row2, lpMatchWrap());
        return bar;
    }

    private Button makeSmallButton(String text) {
        Button b = new Button(this);
        b.setText(text);
        b.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        b.setMinWidth(0);
        b.setPadding(dp(10), 0, dp(10), 0);
        b.setBackgroundColor(Color.TRANSPARENT);
        b.setTextColor(Color.parseColor("#6200EE"));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, dp(36));
        lp.setMargins(dp(4), 0, 0, 0);
        b.setLayoutParams(lp);
        return b;
    }

    private Button makeActionButton(String text, int color) {
        Button b = new Button(this);
        b.setText(text);
        b.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        b.setTextColor(Color.WHITE);
        b.setAllCaps(false);
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(18));
        bg.setColor(color);
        b.setBackground(bg);
        return b;
    }

    private LinearLayout.LayoutParams actionBtnLp() {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                0, dp(40), 1f);
        lp.setMargins(dp(3), 0, dp(3), 0);
        return lp;
    }

    // ------------------------------------------------------------------
    // 列表适配器
    // ------------------------------------------------------------------

    private class AppListAdapter extends BaseAdapter {
        private final Activity activity;
        private final int tabIndex;
        private List<AppClassificationViewModel.AppItem> items = Collections.emptyList();

        AppListAdapter(Activity activity, int tabIndex) {
            this.activity = activity;
            this.tabIndex = tabIndex;
        }

        void setItems(List<AppClassificationViewModel.AppItem> items) {
            this.items = items;
            notifyDataSetChanged();
        }

        @Override public int getCount() { return items.size(); }
        @Override public AppClassificationViewModel.AppItem getItem(int position) { return items.get(position); }
        @Override public long getItemId(int position) { return position; }

        @Override
        public View getView(int position, View convertView, ViewGroup parent) {
            LinearLayout row;
            if (convertView instanceof LinearLayout) {
                row = (LinearLayout) convertView;
            } else {
                row = new LinearLayout(activity);
                row.setOrientation(LinearLayout.HORIZONTAL);
                row.setGravity(Gravity.CENTER_VERTICAL);
                row.setPadding(dp(16), dp(10), dp(16), dp(10));
                row.setBackgroundColor(Color.WHITE);
                // 关键：禁止行被内容撑宽，宽度严格受父容器（ListView）约束，
                // 从根源上杜绝横向滚动条。
                row.setLayoutParams(new android.widget.AbsListView.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT));

                // 复选框（总览栏用于多选；分类栏用于勾选白名单）
                CheckBox cb = new CheckBox(activity);
                cb.setClickable(false); // 点击事件由行级处理
                row.addView(cb, new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));

                LinearLayout textCol = new LinearLayout(activity);
                textCol.setOrientation(LinearLayout.VERTICAL);
                LinearLayout.LayoutParams textLp = new LinearLayout.LayoutParams(
                        0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
                textLp.setMargins(dp(8), 0, 0, 0);
                textCol.setLayoutParams(textLp);

                TextView name = new TextView(activity);
                name.setTextSize(TypedValue.COMPLEX_UNIT_SP, 15);
                name.setTextColor(Color.parseColor("#212121"));
                textCol.addView(name);

                TextView pkg = new TextView(activity);
                pkg.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
                pkg.setTextColor(Color.parseColor("#888888"));
                textCol.addView(pkg);

                row.addView(textCol);

                // 系统应用标记
                TextView sysTag = new TextView(activity);
                sysTag.setTextSize(TypedValue.COMPLEX_UNIT_SP, 10);
                sysTag.setText("系统");
                sysTag.setTextColor(Color.parseColor("#999999"));
                sysTag.setPadding(dp(6), dp(2), dp(6), dp(2));
                GradientDrawable tagBg = new GradientDrawable();
                tagBg.setCornerRadius(dp(4));
                tagBg.setColor(Color.parseColor("#EEEEEE"));
                sysTag.setBackground(tagBg);
                sysTag.setVisibility(View.GONE);
                row.addView(sysTag, new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));

                row.setTag(new Object[]{cb, name, pkg, sysTag});
            }

            AppClassificationViewModel.AppItem item = items.get(position);
            Object[] tags = (Object[]) row.getTag();
            CheckBox cb = (CheckBox) tags[0];
            TextView name = (TextView) tags[1];
            TextView pkg = (TextView) tags[2];
            TextView sysTag = (TextView) tags[3];

            // 按勾选状态区分两种文本显示策略：
            // - 未勾选：固定宽度、单行省略号截断（overflow hidden），不撑宽容器；
            // - 已勾选：自动换行完整展示超长包名，行高随内容自适应增长。
            boolean checked = tabIndex == TAB_OVERVIEW
                    ? viewModel.getSelection().contains(item.packageName)
                    : item.checked;

            name.setText(item.name);
            pkg.setText(item.packageName);
            sysTag.setVisibility(item.system ? View.VISIBLE : View.GONE);

            if (checked) {
                // 换行模式：white-space normal + break-word 语义。
                // 长包名在容器宽度内折行完整展示，不产生横向溢出。
                name.setMaxLines(Integer.MAX_VALUE);
                name.setEllipsize(null);
                pkg.setMaxLines(Integer.MAX_VALUE);
                pkg.setEllipsize(null);
            } else {
                // 截断模式：单行 + 末尾省略号，超出可视范围的文本直接裁剪隐藏。
                name.setMaxLines(1);
                name.setEllipsize(android.text.TextUtils.TruncateAt.END);
                pkg.setMaxLines(1);
                pkg.setEllipsize(android.text.TextUtils.TruncateAt.END);
            }

            if (tabIndex == TAB_OVERVIEW) {
                // 总览栏：复选框表示"已选中待分流"
                cb.setChecked(checked);
                row.setBackgroundColor(checked ? Color.parseColor("#EDE7F6") : Color.WHITE);
            } else {
                // 分类栏：复选框表示"勾选进入白名单"
                cb.setChecked(checked);
                row.setBackgroundColor(checked ? Color.parseColor("#E8F5E9") : Color.WHITE);
            }

            // 分隔线
            row.setPadding(dp(16), dp(10), dp(16), dp(10));
            return row;
        }
    }

    // ------------------------------------------------------------------
    // 交互处理
    // ------------------------------------------------------------------

    private void toggleSelection(int tabIndex, int position) {
        if (tabIndex != TAB_OVERVIEW) {
            // 分类栏：点击切换勾选
            toggleChecked(tabIndex, position);
            return;
        }
        AppClassificationViewModel.AppItem item = adapters[tabIndex].getItem(position);
        Set<String> sel = viewModel.getSelection();
        if (sel.contains(item.packageName)) {
            sel.remove(item.packageName);
        } else {
            sel.add(item.packageName);
        }
        updateSelectionUi();
        adapters[tabIndex].notifyDataSetChanged();
    }

    private void toggleChecked(int tabIndex, int position) {
        AppClassificationViewModel.AppItem item = adapters[tabIndex].getItem(position);
        viewModel.toggleChecked(item.packageName);
        // ViewModel 会回调 onStateChanged 刷新全部栏
    }

    private void onToggleSelectAll(boolean selectAll) {
        int currentTab = tabHost.getCurrentTab();
        List<String> pkgs = new ArrayList<>();
        for (AppClassificationViewModel.AppItem item : getCurrentItems(currentTab)) {
            pkgs.add(item.packageName);
        }
        if (currentTab == TAB_OVERVIEW) {
            viewModel.toggleSelectAll(pkgs, selectAll);
        } else {
            // 分类栏的全选/反选作用于勾选状态
            viewModel.setCheckedBatch(pkgs, selectAll);
        }
        updateSelectionUi();
    }

    private void onMoveSelection(AppClassificationStore.Category category) {
        Set<String> sel = viewModel.getSelection();
        if (sel.isEmpty()) {
            showToast("请先在总览栏勾选要分流的应用");
            return;
        }
        List<String> pkgs = new ArrayList<>(sel);

        // 记录移动前每个应用的分类，用于撤销
        final Map<String, AppClassificationStore.Category> oldCategories = new HashMap<>();
        AppClassificationStore store = AppClassificationStore.getInstance(this);
        for (String pkg : pkgs) {
            AppClassificationStore.AppRecord rec = store.getRecord(pkg);
            oldCategories.put(pkg, rec != null ? rec.category : AppClassificationStore.Category.UNCLASSIFIED);
        }

        viewModel.assignToCategory(pkgs, category);
        viewModel.clearSelection();
        updateSelectionUi();

        final List<String> movedPkgs = pkgs;
        showSnackbar("已移动 " + pkgs.size() + " 个应用", () -> {
            // 撤销：把每个应用恢复到它移动前的分类（按旧分类分组恢复）
            Map<AppClassificationStore.Category, List<String>> byOldCategory = new HashMap<>();
            for (String pkg : movedPkgs) {
                AppClassificationStore.Category old = oldCategories.get(pkg);
                if (old == null) {
                    old = AppClassificationStore.Category.UNCLASSIFIED;
                }
                byOldCategory.computeIfAbsent(old, k -> new ArrayList<>()).add(pkg);
            }
            for (Map.Entry<AppClassificationStore.Category, List<String>> e : byOldCategory.entrySet()) {
                viewModel.assignToCategory(e.getValue(), e.getKey());
            }
        });
    }

    private void onApplyWhitelist() {
        List<String> whitelist = viewModel.applyWhitelist();
        showToast("白名单已应用（" + whitelist.size() + " 个应用）");
    }

    private void showLongPressMenu(int tabIndex, int position) {
        AppClassificationViewModel.AppItem item = adapters[tabIndex].getItem(position);
        String[] options;
        if (tabIndex == TAB_OVERVIEW) {
            options = new String[]{"移入「可能代理」", "移入「不可能代理」", "切换选择"};
        } else {
            options = new String[]{"移回总览", item.checked ? "取消勾选" : "勾选（放行）"};
        }
        // 简化实现：用 Toast 提示 + 直接执行第一个选项的替代方案
        // 完整实现应使用 PopupMenu，此处为保持无依赖用 AlertDialog 风格
        final int finalTab = tabIndex;
        final int finalPos = position;
        android.app.AlertDialog.Builder builder = new android.app.AlertDialog.Builder(this);
        builder.setTitle(item.name);
        builder.setItems(options, (dialog, which) -> {
            if (finalTab == TAB_OVERVIEW) {
                if (which == 0) {
                    viewModel.assignToCategory(Collections.singletonList(item.packageName),
                            AppClassificationStore.Category.MAYBE_PROXY);
                } else if (which == 1) {
                    viewModel.assignToCategory(Collections.singletonList(item.packageName),
                            AppClassificationStore.Category.NEVER_PROXY);
                } else {
                    toggleSelection(finalTab, finalPos);
                }
            } else {
                if (which == 0) {
                    viewModel.moveToOverview(Collections.singletonList(item.packageName));
                    showSnackbar("已移回总览", null);
                } else {
                    viewModel.toggleChecked(item.packageName);
                }
            }
        });
        builder.setNegativeButton("取消", null);
        builder.show();
    }

    // ------------------------------------------------------------------
    // ViewModel 回调（状态同步刷新）
    // ------------------------------------------------------------------

    @Override
    public void onStateChanged(AppClassificationViewModel.UiState state) {
        runOnUiThread(() -> {
            lastSnapshot = null; // 快照在下方重建
            // 更新四栏列表
            setTabItems(TAB_OVERVIEW, state.overview);
            setTabItems(TAB_MAYBE_PROXY, state.maybeProxy);
            setTabItems(TAB_NEVER_PROXY, state.neverProxy);
            setTabItems(TAB_SYSTEM, state.systemApps);

            // 更新计数徽标
            updateBadge(TAB_OVERVIEW, state.countOverview());
            updateBadge(TAB_MAYBE_PROXY, state.countMaybeProxy());
            updateBadge(TAB_NEVER_PROXY, state.countNeverProxy());
            updateBadge(TAB_SYSTEM, state.countSystemApps());

            // 空状态
            updateEmptyState(TAB_OVERVIEW, state.overview.isEmpty());
            updateEmptyState(TAB_MAYBE_PROXY, state.maybeProxy.isEmpty());
            updateEmptyState(TAB_NEVER_PROXY, state.neverProxy.isEmpty());
            updateEmptyState(TAB_SYSTEM, state.systemApps.isEmpty());

            // 扫描中提示
            if (state.scanning) {
                // 可在标题区显示"加载中..."
            }
            if (state.scanError != null) {
                showToast("加载应用列表失败: " + state.scanError);
            }

            updateSelectionUi();
        });
    }

    private void setTabItems(int tabIndex, List<AppClassificationViewModel.AppItem> items) {
        AppListAdapter adapter = adapters[tabIndex];
        if (adapter != null) {
            adapter.setItems(items);
        }
    }

    private List<AppClassificationViewModel.AppItem> getCurrentItems(int tabIndex) {
        AppListAdapter adapter = adapters[tabIndex];
        if (adapter == null) {
            return Collections.emptyList();
        }
        List<AppClassificationViewModel.AppItem> result = new ArrayList<>();
        for (int i = 0; i < adapter.getCount(); i++) {
            result.add(adapter.getItem(i));
        }
        return result;
    }

    private void updateBadge(int tabIndex, int count) {
        TextView badge = countBadges[tabIndex];
        if (badge != null) {
            badge.setText(String.valueOf(count));
            badge.setVisibility(count > 0 ? View.VISIBLE : View.GONE);
        }
    }

    private void updateEmptyState(int tabIndex, boolean empty) {
        if (emptyStates[tabIndex] != null) {
            emptyStates[tabIndex].setVisibility(empty ? View.VISIBLE : View.GONE);
        }
        if (listViews[tabIndex] != null) {
            listViews[tabIndex].setVisibility(empty ? View.GONE : View.VISIBLE);
        }
    }

    private void updateSelectionUi() {
        Set<String> sel = viewModel.getSelection();
        int currentTab = tabHost != null ? tabHost.getCurrentTab() : TAB_OVERVIEW;
        if (currentTab == TAB_OVERVIEW) {
            selectionInfo.setText(sel.isEmpty() ? "未选择应用" : "已选择 " + sel.size() + " 个应用");
            btnMoveToMaybe.setEnabled(!sel.isEmpty());
            btnMoveToNever.setEnabled(!sel.isEmpty());
            btnMoveToOverview.setEnabled(false); // 总览栏无"移回"操作
        } else {
            selectionInfo.setText("当前栏勾选即进入白名单");
            btnMoveToMaybe.setEnabled(false);
            btnMoveToNever.setEnabled(false);
            btnMoveToOverview.setEnabled(true); // 分类栏可移回总览
        }
    }

    // ------------------------------------------------------------------
    // Snackbar 与撤销
    // ------------------------------------------------------------------

    private void showSnackbar(String message, Runnable undoAction) {
        if (snackbarDismissRunnable != null) {
            mainHandler.removeCallbacks(snackbarDismissRunnable);
        }
        snackbarText.setText(message);
        if (undoAction != null) {
            snackbarUndo.setVisibility(View.VISIBLE);
            snackbarUndo.setOnClickListener(v -> {
                undoAction.run();
                dismissSnackbar();
            });
        } else {
            snackbarUndo.setVisibility(View.GONE);
        }
        snackbar.setAlpha(0f);
        snackbar.setTranslationY(dp(20));
        snackbar.animate().alpha(1f).translationY(0).setDuration(200).start();

        snackbarDismissRunnable = this::dismissSnackbar;
        mainHandler.postDelayed(snackbarDismissRunnable, 4000);
    }

    private void dismissSnackbar() {
        snackbar.animate().alpha(0f).translationY(dp(20)).setDuration(200).withEndAction(() -> {
            snackbarUndo.setVisibility(View.GONE);
        }).start();
    }

    private void performUndo() {
        if (!undoStack.isEmpty()) {
            UndoAction action = undoStack.remove(undoStack.size() - 1);
            action.undo();
            showToast("已撤销");
        }
    }

    private void showToast(String msg) {
        Toast.makeText(this, msg, Toast.LENGTH_SHORT).show();
    }

    // ------------------------------------------------------------------
    // 工具方法
    // ------------------------------------------------------------------

    private int dp(int value) {
        return (int) TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, value,
                getResources().getDisplayMetrics());
    }

    private LinearLayout.LayoutParams lpMatchWrap() {
        return new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT);
    }

    private FrameLayout.LayoutParams matchParent() {
        return new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT);
    }

    /** 简单的 ListView 封装（避免与系统 ListView 的滚动冲突）。 */
    private static class ListViewEx extends android.widget.ListView {
        ListViewEx(Context context) {
            super(context);
            setDivider(null);
            setDividerHeight(0);
            setBackgroundColor(Color.WHITE);
        }
    }
}