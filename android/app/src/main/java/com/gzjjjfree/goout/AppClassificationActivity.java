package com.gzjjjfree.goout;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.res.ColorStateList;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.StateListDrawable;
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
 * 应用分类设置界面（四栏标签布局，纯 Android 原生 View，无 Jetpack 依赖）。
 *
 * <p>布局风格仿 Fyne 主界面 AppTabs：顶部为一行等宽标签（选中项蓝色文字 +
 * 底部 2dp 蓝色指示条），点击标签时下方内容区只显示该栏的应用列表，
 * 其余栏隐藏（VISIBLE/GONE 切换，各栏 View 常驻内容容器，
 * 因此搜索词、列表数据与滚动位置在切换后自然保留）。
 * 分流按钮（→ 代理 / → 不代理 / → 总览）悬浮在列表框内部右上角，
 * 不随列表滚动，也不与列表并列占用宽度。
 *
 * <p>四栏结构（手机屏幕小，同一时刻只显示当前栏）：
 * <ol>
 *   <li><b>总览</b>：仅显示未归类（UNCLASSIFIED）的应用，系统应用默认不在此列。
 *       分类互斥：每个应用只归属一个分类、只出现在一个分栏中，各分栏显示内容严格由
 *       应用的当前分类推导。核心职责是分流：用户勾选后通过列表框内悬浮的按钮
 *       （→ 代理 / → 不代理）把应用分配到第二栏或第三栏。分类栏列表框内另有悬浮的
 *       「→ 总览」按钮可移回。</li>
 *   <li><b>需要代理</b>：需要走代理的应用可归类到此。</li>
 *   <li><b>不需要代理</b>：不需要走代理的应用可归类到此。</li>
 *   <li><b>系统应用</b>：系统应用默认归类在此。「恢复默认」把系统应用重置回此栏后，
 *       它们只出现在此栏，不再出现在总览栏。</li>
 * </ol>
 *
 * <p>白名单语义（统一）：白名单是独立于分类与勾选的布尔状态（whitelisted），任何分类移动
 * 都不清除。最终生效的代理白名单 = 所有 whitelisted=true 的应用包名并集。
 * 用户通过底部「应用白名单」按钮显式设置/取消：当前栏已勾选的应用加入白名单，
 * 未勾选的应用取消白名单（所有栏同一逻辑；总览栏无勾选时点击 = 取消总览栏所有应用白名单）。
 * 白名单应用仅以浅蓝底色标识，与勾选状态无关（复选框只反映勾选/选中状态）。
 *
 * <p>状态同步机制：所有分类/勾选操作都通过 {@link AppClassificationViewModel} 修改
 * {@link AppClassificationStore}（持久化），随后 ViewModel 重算四栏快照并通过
 * {@link AppClassificationViewModel.Listener} 回调本 Activity 刷新全部四栏，
 * 保证"分类互斥：每个应用只出现在一个分栏，各分栏显示严格由分类推导"的
 * 不变量始终成立。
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
    private static final int TAB_COUNT = 4;

    // ------------------------------------------------------------------
    // 字符串常量（统一维护界面文案，避免硬编码散落在布局代码中）。
    // 说明：本项目 APK 由 Fyne/Go 构建流程注入单个 classes.dex，
    // 无法引入 AndroidX AppCompat，也没有 res/values/strings.xml 资源
    // 编译流程（CI 仅 javac + d8），因此用 Java 常量集中管理文案；
    // 若未来迁移到标准 Gradle 工程，应把这些常量迁移到
    // res/values/strings.xml（默认中文）与 res/values-en/strings.xml
    // （英文翻译），并改用 getString() 读取。
    // ------------------------------------------------------------------

    /** 总览栏固定按钮：把选中应用分流到「需要代理」栏。 */
    static final String SIDE_BTN_MOVE_TO_PROXY = "→ 代理";
    /** 总览栏固定按钮：把选中应用分流到「不需要代理」栏。 */
    static final String SIDE_BTN_MOVE_TO_NO_PROXY = "→ 不代理";
    /** 上述按钮的无障碍描述（TalkBack 朗读），与按钮文案语义一致。 */
    static final String SIDE_BTN_MOVE_TO_PROXY_DESC = "需要代理";
    static final String SIDE_BTN_MOVE_TO_NO_PROXY_DESC = "不需要代理";
    /** 分类栏固定按钮：把本栏应用移回总览。 */
    static final String SIDE_BTN_MOVE_TO_OVERVIEW = "→ 总览";
    static final String SIDE_BTN_MOVE_TO_OVERVIEW_DESC = "移回总览";
    /** 系统应用栏固定按钮：把所有系统应用移回「系统应用」栏（恢复默认分类）。 */
    static final String SIDE_BTN_RESET_SYSTEM = "恢复默认";
    static final String SIDE_BTN_RESET_SYSTEM_DESC = "把所有系统应用移回系统应用栏";
    /** 顶部返回按钮的无障碍描述。 */
    static final String BACK_BUTTON_DESC = "返回上一级";

    /** 仿 Fyne AppTabs 配色：选中蓝色 / 未选中灰色 / 底部指示条。 */
    private static final String TAB_ACTIVE_COLOR = "#1976D2";
    private static final String TAB_INACTIVE_COLOR = "#757575";
    private static final String TAB_INDICATOR_COLOR = "#1976D2";

    /** 侧边分流按钮三态配色：未选中（启用但无勾选应用）背景/文字、禁用背景/文字。 */
    private static final int SIDE_BTN_UNSELECTED_BG = 0xFFE0E0E0;
    private static final int SIDE_BTN_UNSELECTED_TEXT = 0xFF424242;
    private static final int SIDE_BTN_DISABLED_BG = 0xFFBDBDBD;
    private static final int SIDE_BTN_DISABLED_TEXT = 0xFF757575;

    private AppClassificationViewModel viewModel;
    /** 当前选中的标签索引（替代原 TabHost.getCurrentTab()）。初始化为 -1 表示尚未选中任何标签。 */
    private int currentTab = -1;
    /** 顶部标签行容器（4 个标签 TextView）。 */
    private LinearLayout tabRow;
    /** 标签文字视图数组（用于切换选中样式）。 */
    private TextView[] tabLabels = new TextView[TAB_COUNT];
    /** 标签底部指示条视图数组。 */
    private View[] tabIndicators = new View[TAB_COUNT];
    /** 内容容器：同一时刻只显示当前栏的 View。 */
    private FrameLayout tabContentFrame;
    /** 每栏内容 View（切换 VISIBLE/GONE，保留滚动位置与搜索词）。 */
    private View[] tabContents = new View[TAB_COUNT];
    /** 每栏 ListView 的滚动位置缓存（切换标签时恢复）。 */
    private int[] tabScrollPositions = new int[TAB_COUNT];

    // 每栏的列表与搜索框
    private ListViewEx[] listViews = new ListViewEx[4];
    private EditText[] searchEdits = new EditText[4];
    private TextView[] countBadges = new TextView[4];
    private LinearLayout[] emptyStates = new LinearLayout[4];
    private AppListAdapter[] adapters = new AppListAdapter[4];

    // 底部操作栏（多选模式）
    private LinearLayout bottomBar;
    private TextView selectionInfo;
    private Button btnSelectAll;
    private Button btnInvertSelect;
    private Button btnApplyWhitelist;

    // 悬浮分流按钮（总览栏：→ 代理 / → 不代理；分类栏：→ 总览），
    // 悬浮在列表容器（FrameLayout）内部右上角，不随列表滚动，也不与列表并列占宽。
    private Button[] sideButtons = new Button[TAB_COUNT];
    /** 总览栏有两个悬浮按钮（→ 代理 / → 不代理），禁用状态需同时更新。 */
    private Button[] overviewSideButtons = new Button[0];
    /** 系统应用栏的「恢复默认」悬浮按钮（与「→ 总览」并列），禁用状态单独更新。 */
    private Button resetDefaultButton;
    private LinearLayout[] sideButtonColumns = new LinearLayout[TAB_COUNT];
    private boolean narrowLayout = false;
    private int narrowThresholdPx = 0;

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
        narrowThresholdPx = dp(360);
        viewModel = new AppClassificationViewModel(this);
        viewModel.setListener(this);
        buildUi();
        applyNarrowLayoutIfNeeded();
        viewModel.refresh();
        
        // 修复：强制触发一次重绘，确保 GradientDrawable 背景在首帧渲染时被正确应用。
        // 问题根因：Button 的 GradientDrawable 背景在 onCreate 中设置后，
        // 如果 Activity 的首帧渲染发生在背景 Drawable 完全初始化之前，
        // 按钮会显示为黑色（默认背景色）。通过 post() 强制重绘可以解决此问题。
        if (btnApplyWhitelist != null) {
            btnApplyWhitelist.post(() -> {
                btnApplyWhitelist.invalidate();
                btnApplyWhitelist.requestLayout();
            });
        }
    }

    @Override
    public void onConfigurationChanged(android.content.res.Configuration newConfig) {
        super.onConfigurationChanged(newConfig);
        // 屏幕尺寸/方向变化时重新评估窄屏布局（按钮列竖排 ↔ 横排）
        applyNarrowLayoutIfNeeded();
    }

    @Override
    protected void onDestroy() {
        super.onDestroy();
        // 退出界面时彻底重置勾选状态：无论是返回键、关闭、销毁还是进程被杀，
        // 重新进入时所有条目必须处于未勾选状态。
        viewModel.clearChecked();
        viewModel.setListener(null);
        viewModel.shutdown();
    }

    /**
     * 系统返回键 / 手势返回 / 预测性返回手势的统一出口。
     *
     * <p>返回策略（与 buildUi 中工具栏注释一致）：
     * <ul>
     *   <li>只调用一次 {@link #finish()}，仅出栈一层，回到上一级页面；
     *       不会重复 pop，也不会退出整个应用（本 Activity 由 Go/Fyne 侧
     *       通过 JNI 以 FLAG_ACTIVITY_NEW_TASK 启动，finish 后回到启动方）。</li>
     *   <li>本界面所有分类/勾选操作均通过 {@link AppClassificationStore}
     *       即时持久化，不存在未保存的草稿，因此无需保存确认，直接返回。
     *       选择"无需确认"的原因：数据模型为即时写入的键值对，没有事务性
     *       编辑会话，确认框只会增加操作成本。</li>
     *   <li>调用 super.onBackPressed() 让框架完成默认出栈行为，
     *       避免自行 finish 与框架默认行为叠加导致的双重出栈。</li>
     * </ul>
     */
    @Override
    @SuppressWarnings("deprecation") // 项目未引入 AndroidX appcompat，OnBackPressedDispatcher 不可用；
                                     // Activity.onBackPressed 是框架级返回回调，系统返回键/手势/预测性返回
                                     // 手势最终都会回调到这里（API 33+ 默认行为亦然），单一出口即可。
    public void onBackPressed() {
        // 若软键盘处于展开状态，第一次返回先收起键盘（Android 框架默认行为，
        // 这里显式处理以保证与预测性返回手势一致）。
        View focus = getCurrentFocus();
        if (focus != null) {
            InputMethodManager imm = (InputMethodManager) getSystemService(Context.INPUT_METHOD_SERVICE);
            if (imm != null && imm.isActive(focus)) {
                imm.hideSoftInputFromWindow(focus.getWindowToken(), 0);
                focus.clearFocus();
                return;
            }
        }
        super.onBackPressed();
    }

    // ------------------------------------------------------------------
    // UI 构建
    // ------------------------------------------------------------------

    private void buildUi() {
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackgroundColor(Color.parseColor("#F5F5F5"));

        // 顶部工具栏：返回箭头 + 标题。
        // 返回能力说明：
        // 1. 点击返回箭头 → finish()，只出栈一层，回到上一级（Go/Fyne 侧通过
        //    JNI 启动本 Activity 时携带 FLAG_ACTIVITY_NEW_TASK，本 Activity
        //    位于任务栈顶，finish() 即回到启动它的界面）。
        // 2. 系统返回键 / 手势返回 / 预测性返回手势：Android 13+ 的
        //    OnBackPressedDispatcher 与旧版 onKeyDown(KEYCODE_BACK) 最终都
        //    走 Activity 的返回回调；这里重写 onBackPressed() 统一处理，
        //    内部只调用一次 finish()，不会重复 pop、不会退出整个应用。
        //    （本项目未引入 AndroidX appcompat，OnBackPressedDispatcher
        //    不可用；Activity.onBackPressed 是框架级回调，系统返回键、
        //    手势返回与预测性返回手势在 API < 33 时均会回调到它，
        //    API 33+  predictive back 默认行为也是触发 onBackPressed，
        //    因此单一出口即可覆盖全部返回路径。）
        // 3. 未保存改动策略：本界面的所有分类/勾选操作都通过
        //    AppClassificationStore 即时持久化（SharedPreferences），
        //    不存在"未保存的草稿"，因此返回前无需保存确认，直接 finish()。
        //    选择"自动放弃/无需确认"的原因：数据模型是即时写入的键值对，
        //    没有事务性编辑会话，弹确认框反而增加操作成本。
        LinearLayout toolbar = new LinearLayout(this);
        toolbar.setOrientation(LinearLayout.HORIZONTAL);
        toolbar.setGravity(Gravity.CENTER_VERTICAL);
        toolbar.setBackgroundColor(Color.WHITE);
        toolbar.setElevation(dp(2));
        toolbar.setLayoutParams(lpMatchWrap());

        TextView btnBack = new TextView(this);
        btnBack.setText("←");
        btnBack.setTextSize(TypedValue.COMPLEX_UNIT_SP, 22);
        btnBack.setTypeface(null, Typeface.BOLD);
        btnBack.setTextColor(Color.parseColor("#1976D2"));
        btnBack.setGravity(Gravity.CENTER);
        btnBack.setPadding(dp(16), dp(10), dp(16), dp(10));
        btnBack.setContentDescription(BACK_BUTTON_DESC);
        btnBack.setOnClickListener(v -> finish());
        toolbar.addView(btnBack, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        TextView title = new TextView(this);
        title.setText("应用代理分类");
        title.setTextSize(TypedValue.COMPLEX_UNIT_SP, 20);
        title.setTypeface(null, Typeface.BOLD);
        title.setPadding(dp(4), dp(12), dp(16), dp(12));
        toolbar.addView(title, new LinearLayout.LayoutParams(
                0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

        root.addView(toolbar);

        TextView subtitle = new TextView(this);
        subtitle.setText("勾选后点击底部「应用白名单」按钮加入白名单；白名单应用流量走代理，" +
                "非白名单流量直接到物理网卡。白名单独立于分类，任何移动都不清除。");
        subtitle.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        subtitle.setTextColor(Color.parseColor("#666666"));
        subtitle.setPadding(dp(16), dp(8), dp(16), dp(8));
        root.addView(subtitle, lpMatchWrap());

        // 顶部标签行 + 下方内容区（仿 Fyne AppTabs 风格：
        // 选中项蓝色文字 + 底部指示条，点击标签时下方只显示该栏内容）
        LinearLayout tabHostWrapper = new LinearLayout(this);
        tabHostWrapper.setOrientation(LinearLayout.VERTICAL);
        tabHostWrapper.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        // 标签行：4 个等宽标签，底部带 1dp 分隔线
        tabRow = new LinearLayout(this);
        tabRow.setOrientation(LinearLayout.HORIZONTAL);
        tabRow.setBackgroundColor(Color.WHITE);
        tabRow.setElevation(dp(2));

        // 内容容器：同一时刻只显示当前栏
        tabContentFrame = new FrameLayout(this);
        tabContentFrame.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        // 构建四个栏内容并注册标签
        addTab(TAB_OVERVIEW, "总览", buildOverviewTab());
        addTab(TAB_MAYBE_PROXY, "需要代理", buildCategoryTab(TAB_MAYBE_PROXY));
        addTab(TAB_NEVER_PROXY, "不需要代理", buildCategoryTab(TAB_NEVER_PROXY));
        addTab(TAB_SYSTEM, "系统应用", buildCategoryTab(TAB_SYSTEM));

        tabHostWrapper.addView(tabRow);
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

        // 修复：snackbar 初始必须整体隐藏。
        // 问题根因：snackbar 初始 alpha=1 且无 translationY，而 snackbarContainer
        // 以 WRAP_CONTENT 高度贴在 contentRoot 底部（Gravity.BOTTOM），
        // 冷启动时 snackbar 虽无文字（高度≈padding 20dp），但深色背景 #323232
        // 宽度 MATCH_PARENT 直达两侧屏幕边沿，恰好遮挡底部操作栏中
        // 「应用白名单」按钮（高 40dp）的大部分区域，呈现为一长条黑色方块。
        // 只有当 showSnackbar() 被调用（如"已移动 N 个应用"）时 alpha 动画
        // 才触发重绘，按钮才"看起来"恢复正常显示。
        snackbar.setAlpha(0f);
        snackbar.setVisibility(View.INVISIBLE);

        // 把 snackbar 加到内容层之上（用 FrameLayout 包裹 root）
        FrameLayout contentRoot = new FrameLayout(this);
        contentRoot.addView(root, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        contentRoot.addView(snackbarContainer, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM));
        setContentView(contentRoot);

        // 初始显示第一栏并刷新标签样式
        switchTab(TAB_OVERVIEW);
        updateTabStyles();
    }

    /**
     * 注册一个标签：在顶部标签行添加「标签文字 + 计数徽标 + 底部指示条」，
     * 并把栏内容加入内容容器（初始隐藏，切换时显示）。
     * 仿 Fyne AppTabs 风格：选中项蓝色文字 + 底部 2dp 蓝色指示条。
     */
    private void addTab(int index, String label, View content) {
        // 标签单元格：垂直排列（文字行 + 底部指示条），宽度均分标签行
        LinearLayout cell = new LinearLayout(this);
        cell.setOrientation(LinearLayout.VERTICAL);
        cell.setGravity(Gravity.CENTER_HORIZONTAL);
        cell.setLayoutParams(new LinearLayout.LayoutParams(
                0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        final int tabIndex = index;
        cell.setOnClickListener(v -> switchTab(tabIndex));

        // 文字行：标签文字 + 计数徽标，水平居中
        LinearLayout textRow = new LinearLayout(this);
        textRow.setOrientation(LinearLayout.HORIZONTAL);
        textRow.setGravity(Gravity.CENTER);
        textRow.setPadding(dp(4), dp(10), dp(4), dp(6));

        TextView text = new TextView(this);
        text.setText(label);
        text.setTextSize(TypedValue.COMPLEX_UNIT_SP, 14);
        text.setSingleLine(true);
        text.setEllipsize(android.text.TextUtils.TruncateAt.END);
        textRow.addView(text, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        TextView badge = new TextView(this);
        badge.setTextSize(TypedValue.COMPLEX_UNIT_SP, 10);
        badge.setTextColor(Color.WHITE);
        badge.setGravity(Gravity.CENTER);
        GradientDrawable bg = new GradientDrawable();
        bg.setShape(GradientDrawable.RECTANGLE);
        bg.setCornerRadius(dp(8));
        bg.setColor(Color.parseColor(TAB_ACTIVE_COLOR));
        badge.setBackground(bg);
        int padH = dp(5);
        badge.setPadding(padH, 0, padH, 0);
        LinearLayout.LayoutParams badgeLp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, dp(16));
        badgeLp.setMargins(dp(4), 0, 0, 0);
        textRow.addView(badge, badgeLp);

        cell.addView(textRow);

        // 底部指示条：选中时可见（2dp 蓝色），未选中时透明占位
        View indicator = new View(this);
        indicator.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, dp(2)));
        indicator.setBackgroundColor(Color.TRANSPARENT);
        cell.addView(indicator);

        tabRow.addView(cell);
        tabLabels[index] = text;
        tabIndicators[index] = indicator;
        countBadges[index] = badge;

        // 栏内容加入内容容器，初始隐藏
        content.setVisibility(View.GONE);
        tabContents[index] = content;
        tabContentFrame.addView(content, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
    }

    /**
     * 切换标签：保存当前栏滚动位置 → 隐藏旧栏 → 显示新栏 → 恢复新栏滚动位置。
     * 各栏内容 View 始终存在于内容容器中（仅切换 VISIBLE/GONE），
     * 因此搜索词、列表数据、滚动位置在切换后自然保留。
     */
    private void switchTab(int index) {
        if (index < 0 || index >= TAB_COUNT || index == currentTab) {
            return;
        }
        // 保存旧栏滚动位置（仅当 currentTab 有效时）
        if (currentTab >= 0 && currentTab < TAB_COUNT && listViews[currentTab] != null) {
            tabScrollPositions[currentTab] = listViews[currentTab].getFirstVisiblePosition();
        }
        // 隐藏旧栏、显示新栏（仅当 currentTab 有效时）
        if (currentTab >= 0 && currentTab < TAB_COUNT && tabContents[currentTab] != null) {
            tabContents[currentTab].setVisibility(View.GONE);
        }
        currentTab = index;
        if (tabContents[currentTab] != null) {
            tabContents[currentTab].setVisibility(View.VISIBLE);
        }
        // 恢复新栏滚动位置
        if (listViews[currentTab] != null) {
            listViews[currentTab].setSelection(tabScrollPositions[currentTab]);
        }
        updateTabStyles();
        updateSelectionUi();
    }

    /** 刷新标签行样式：选中项蓝色文字 + 蓝色指示条，未选中灰色 + 透明。 */
    private void updateTabStyles() {
        for (int i = 0; i < TAB_COUNT; i++) {
            boolean active = (i == currentTab);
            if (tabLabels[i] != null) {
                tabLabels[i].setTextColor(Color.parseColor(
                        active ? TAB_ACTIVE_COLOR : TAB_INACTIVE_COLOR));
            }
            if (tabIndicators[i] != null) {
                tabIndicators[i].setBackgroundColor(Color.parseColor(
                        active ? TAB_INDICATOR_COLOR : "#00000000"));
            }
        }
    }

    /** 第一栏：总览（带分流操作提示 + 悬浮在列表框内的分流按钮）。 */
    private View buildOverviewTab() {
        LinearLayout container = new LinearLayout(this);
        container.setOrientation(LinearLayout.VERTICAL);

        container.addView(buildSearchBar(TAB_OVERVIEW));

        // 操作提示
        TextView hint = new TextView(this);
        hint.setText("总览仅显示未归类的应用，系统应用默认不在此列。");
        hint.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        hint.setTextColor(Color.parseColor("#888888"));
        hint.setPadding(dp(16), dp(4), dp(16), dp(4));
        container.addView(hint, lpMatchWrap());

        // 内容区：列表占满剩余空间，分流按钮悬浮在列表框内部右上角
        FrameLayout contentFrame = new FrameLayout(this);
        contentFrame.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        FrameLayout listContainer = new FrameLayout(this);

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

        emptyStates[TAB_OVERVIEW] = buildEmptyState("暂无应用", "未检测到已安装应用");
        listContainer.addView(emptyStates[TAB_OVERVIEW], matchParent());

        contentFrame.addView(listContainer, matchParent());

        // 悬浮按钮列：→ 代理 / → 不代理（竖向排列，悬浮在列表框内右上角，
        // 不随列表滚动，也不与列表并列占用宽度）。
        // 文案通过字符串常量统一维护（见类顶部 SIDE_BTN_* 常量），
        // 不硬编码在布局代码中；contentDescription 同步设置，供 TalkBack 朗读。
        LinearLayout sideColumn = new LinearLayout(this);
        sideColumn.setOrientation(LinearLayout.VERTICAL);
        sideColumn.setGravity(Gravity.TOP | Gravity.END);
        sideButtonColumns[TAB_OVERVIEW] = sideColumn;

        Button btnMaybe = makeSideButton(SIDE_BTN_MOVE_TO_PROXY, Color.parseColor("#9C6ADE"));
        btnMaybe.setContentDescription(SIDE_BTN_MOVE_TO_PROXY_DESC);
        btnMaybe.setOnClickListener(v -> onMoveSelection(AppClassificationStore.Category.MAYBE_PROXY));
        sideButtons[TAB_OVERVIEW] = btnMaybe;
        sideColumn.addView(btnMaybe, sideBtnLp());

        Button btnNever = makeSideButton(SIDE_BTN_MOVE_TO_NO_PROXY, Color.parseColor("#B26A00"));
        btnNever.setContentDescription(SIDE_BTN_MOVE_TO_NO_PROXY_DESC);
        btnNever.setOnClickListener(v -> onMoveSelection(AppClassificationStore.Category.NEVER_PROXY));
        sideColumn.addView(btnNever, sideBtnLp());

        // 记录总览栏的两个悬浮按钮，禁用状态需同时更新
        overviewSideButtons = new Button[]{btnMaybe, btnNever};

        // 悬浮在列表框内部右上角（FrameLayout 子 View 叠加定位）
        contentFrame.addView(sideColumn, floatingSideColumnLp());

        container.addView(contentFrame);
        return container;
    }

    /** 第二/三/四栏：分类列表（勾选机制 + 悬浮在列表框内的「→ 总览」按钮）。 */
    private View buildCategoryTab(int tabIndex) {
        LinearLayout container = new LinearLayout(this);
        container.setOrientation(LinearLayout.VERTICAL);

        container.addView(buildSearchBar(tabIndex));

        // 栏内说明
        TextView hint = new TextView(this);
        if (tabIndex == TAB_MAYBE_PROXY) {
            hint.setText("需要走代理的应用可归类到此。");
        } else if (tabIndex == TAB_NEVER_PROXY) {
            hint.setText("不需要走代理的应用可归类到此。");
        } else {
            hint.setText("系统应用默认归类在此。");
        }
        hint.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        hint.setTextColor(Color.parseColor("#888888"));
        hint.setPadding(dp(16), dp(4), dp(16), dp(4));
        container.addView(hint, lpMatchWrap());

        // 内容区：列表占满剩余空间，「→ 总览」按钮悬浮在列表框内部右上角
        FrameLayout contentFrame = new FrameLayout(this);
        contentFrame.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        FrameLayout listContainer = new FrameLayout(this);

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

        contentFrame.addView(listContainer, matchParent());

        // 悬浮按钮列：→ 总览（把本栏应用移回总览），悬浮在列表框内右上角，
        // 不随列表滚动，也不与列表并列占用宽度。
        LinearLayout sideColumn = new LinearLayout(this);
        sideColumn.setOrientation(LinearLayout.VERTICAL);
        sideColumn.setGravity(Gravity.TOP | Gravity.END);
        sideButtonColumns[tabIndex] = sideColumn;

        Button btnBack = makeSideButton(SIDE_BTN_MOVE_TO_OVERVIEW, Color.parseColor("#757575"));
        btnBack.setContentDescription(SIDE_BTN_MOVE_TO_OVERVIEW_DESC);
        btnBack.setOnClickListener(v -> onMoveSelection(AppClassificationStore.Category.UNCLASSIFIED));
        sideButtons[tabIndex] = btnBack;
        sideColumn.addView(btnBack, sideBtnLp());

        // 系统应用栏额外提供「恢复默认」按钮：把所有系统应用移回「系统应用」栏。
        if (tabIndex == TAB_SYSTEM) {
            Button btnReset = makeSideButton(SIDE_BTN_RESET_SYSTEM, Color.parseColor("#00897B"));
            btnReset.setContentDescription(SIDE_BTN_RESET_SYSTEM_DESC);
            btnReset.setOnClickListener(v -> onResetSystemDefaults());
            resetDefaultButton = btnReset;
            sideColumn.addView(btnReset, sideBtnLp());
        }

        // 悬浮在列表框内部右上角（FrameLayout 子 View 叠加定位）
        contentFrame.addView(sideColumn, floatingSideColumnLp());

        container.addView(contentFrame);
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
        // 空状态提示（"暂无应用"等）在列表区域内水平+垂直完全居中显示
        empty.setGravity(Gravity.CENTER);
        empty.setVisibility(View.GONE);

        TextView t = new TextView(this);
        t.setText(title);
        t.setTextSize(TypedValue.COMPLEX_UNIT_SP, 16);
        t.setTextColor(Color.parseColor("#999999"));
        t.setGravity(Gravity.CENTER_HORIZONTAL);
        t.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        empty.addView(t);

        TextView d = new TextView(this);
        d.setText(desc);
        d.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        d.setTextColor(Color.parseColor("#BBBBBB"));
        d.setPadding(0, dp(4), 0, 0);
        d.setGravity(Gravity.CENTER_HORIZONTAL);
        d.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        empty.addView(d);

        return empty;
    }

    /** 底部操作栏：多选信息 + 批量操作按钮。 */
    private LinearLayout buildBottomBar() {
        LinearLayout bar = new LinearLayout(this);
        bar.setOrientation(LinearLayout.VERTICAL);
        bar.setBackgroundColor(Color.WHITE);
        bar.setElevation(dp(4));

        // 第一行：全局代理开关 + 选择信息 + 全选/反选
        LinearLayout row1 = new LinearLayout(this);
        row1.setOrientation(LinearLayout.HORIZONTAL);
        row1.setGravity(Gravity.CENTER_VERTICAL);
        row1.setPadding(dp(12), dp(6), dp(12), dp(2));

        // 全局代理复选框
        CheckBox cbGlobalProxy = new CheckBox(this);
        cbGlobalProxy.setText("全局代理");
        cbGlobalProxy.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        cbGlobalProxy.setTextColor(Color.parseColor("#212121"));
        cbGlobalProxy.setChecked(viewModel.isGlobalProxyEnabled());
        cbGlobalProxy.setOnCheckedChangeListener((buttonView, isChecked) -> {
            viewModel.setGlobalProxyEnabled(isChecked);
            updateSelectionUi();
        });
        row1.addView(cbGlobalProxy, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        selectionInfo = new TextView(this);
        selectionInfo.setText("未选择应用");
        selectionInfo.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        selectionInfo.setTextColor(Color.parseColor("#666666"));
        selectionInfo.setLayoutParams(new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        // 选择信息可能包含长包名列表：单行省略号截断，禁止撑宽底部操作栏。
        selectionInfo.setSingleLine(true);
        selectionInfo.setEllipsize(android.text.TextUtils.TruncateAt.END);
        selectionInfo.setPadding(dp(8), 0, 0, 0);
        row1.addView(selectionInfo);

        btnSelectAll = makeSmallButton("全选");
        btnSelectAll.setOnClickListener(v -> onToggleSelectAll(true));
        row1.addView(btnSelectAll);

        btnInvertSelect = makeSmallButton("反选");
        btnInvertSelect.setOnClickListener(v -> onToggleSelectAll(false));
        row1.addView(btnInvertSelect);

        bar.addView(row1, lpMatchWrap());

        // 第二行：分流操作按钮（仅保留「应用白名单」；分流按钮悬浮在各栏列表框内右上角）
        LinearLayout row2 = new LinearLayout(this);
        row2.setOrientation(LinearLayout.HORIZONTAL);
        row2.setPadding(dp(12), dp(2), dp(12), dp(8));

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
        
        // 修复：禁用 StateListAnimator 防止初始渲染时背景被系统样式覆盖
        b.setStateListAnimator(null);
        b.setElevation(0f);
        
        // 修复：使用 StateListDrawable 包装 GradientDrawable，确保背景在所有状态下都能正确渲染。
        // 问题根因：Button 的 GradientDrawable 背景在首帧渲染时未被正确绘制，
        // 使用 StateListDrawable 可以确保背景 Drawable 被正确初始化和渲染。
        GradientDrawable normal = makeActionButtonDrawable(color, 0);
        GradientDrawable pressed = makeActionButtonDrawable(mixWithWhite(color, 0.25f), 0);
        StateListDrawable states = new StateListDrawable();
        states.addState(new int[]{android.R.attr.state_pressed}, pressed);
        states.addState(new int[]{}, normal);
        
        b.setBackgroundDrawable(states);
        b.setEnabled(true);
        b.setClickable(true);
        b.setFocusable(true);
        
        return b;
    }
    
    /** 构建应用白名单按钮的背景 Drawable（圆角矩形）。 */
    private GradientDrawable makeActionButtonDrawable(int color, int strokeWidth) {
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(18));
        bg.setColor(color);
        if (strokeWidth > 0) {
            bg.setStroke(strokeWidth, Color.WHITE);
        }
        return bg;
    }

    private LinearLayout.LayoutParams actionBtnLp() {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                0, dp(40), 1f);
        lp.setMargins(dp(3), 0, dp(3), 0);
        return lp;
    }

    /**
     * 创建悬浮分流按钮（胶囊形，固定宽度，文案不换行）。
     * 颜色通过 GradientDrawable 设置，禁用/启用状态由 updateSideButtonState() 切换背景色。
     */
    private Button makeSideButton(String text, int color) {
        Button b = new Button(this);
        b.setText(text);
        b.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        b.setTextColor(Color.WHITE);
        b.setAllCaps(false);
        b.setSingleLine(true);
        b.setMinWidth(0);
        b.setMinHeight(0);
        b.setPadding(dp(10), 0, dp(10), 0);
        
        // 修复：禁用 StateListAnimator 防止初始渲染时背景被系统样式覆盖
        b.setStateListAnimator(null);
        b.setElevation(0f);
        // 允许获得焦点以触发 focused 态样式（键盘/方向键导航时可见）
        b.setFocusable(true);
        
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(20));
        bg.setColor(color);
        
        // 修复：使用 setBackgroundDrawable 确保背景立即应用
        b.setBackgroundDrawable(bg);
        
        b.setTag(color);
        return b;
    }

    /** 悬浮按钮的布局参数：固定宽度 88dp、高度 40dp、按钮间距 8dp。 */
    private LinearLayout.LayoutParams sideBtnLp() {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                dp(88), dp(40));
        lp.setMargins(0, dp(8), 0, 0);
        return lp;
    }

    /**
     * 悬浮按钮列在列表容器（FrameLayout）内的布局参数：
     * 悬浮于列表框内部右上角，不随列表滚动，也不与列表并列占用宽度。
     */
    private FrameLayout.LayoutParams floatingSideColumnLp() {
        FrameLayout.LayoutParams lp = new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.gravity = Gravity.TOP | Gravity.END;
        lp.rightMargin = dp(8);
        lp.topMargin = dp(8);
        return lp;
    }

    /**
     * 窄屏（<360dp）适配：悬浮按钮列改为横向排列（按钮等宽均分），
     * 仍然悬浮在列表框内部右上角。按钮本身不重建，仅改变
     * 按钮列的方向与按钮的 LayoutParams。
     */
    private void applyNarrowLayoutIfNeeded() {
        boolean narrow = getResources().getDisplayMetrics().widthPixels < narrowThresholdPx;
        if (narrow == narrowLayout) {
            return; // 布局模式未变化，无需重建
        }
        narrowLayout = narrow;
        for (int i = 0; i < TAB_COUNT; i++) {
            LinearLayout col = sideButtonColumns[i];
            if (col == null) {
                continue;
            }
            if (narrow) {
                // 窄屏：悬浮按钮列横排，按钮等宽均分
                col.setOrientation(LinearLayout.HORIZONTAL);
                col.setGravity(Gravity.END);
                applySideButtonLayouts(col, true);
            } else {
                // 宽屏：悬浮按钮列竖排，按钮固定宽度
                col.setOrientation(LinearLayout.VERTICAL);
                col.setGravity(Gravity.TOP | Gravity.END);
                applySideButtonLayouts(col, false);
            }
        }
        // 布局切换后刷新按钮启用/选中状态
        for (int i = 0; i < TAB_COUNT; i++) {
            updateSideButtonState(i);
        }
    }

    /**
     * 批量更新按钮列内所有按钮的 LayoutParams（不重建按钮，仅改布局参数）。
     * narrow=true：横排等宽（weight=1）；narrow=false：竖排固定宽度 88dp。
     */
    private void applySideButtonLayouts(LinearLayout col, boolean narrow) {
        int count = col.getChildCount();
        for (int j = 0; j < count; j++) {
            View child = col.getChildAt(j);
            LinearLayout.LayoutParams lp;
            if (narrow) {
                lp = new LinearLayout.LayoutParams(dp(88), dp(40));
                lp.setMargins(dp(4), 0, dp(4), 0);
            } else {
                lp = sideBtnLp();
            }
            col.updateViewLayout(child, lp);
        }
    }

    /**
     * 更新某个栏的悬浮分流按钮的完整状态（启用/禁用 + 选中/未选中）。
     *
     * <p>状态语义：
     * <ul>
     *   <li>总览栏（→ 代理 / → 不代理）：有选中应用 = 选中态（按钮原色），
     *       无选中应用 = 未选中态（浅灰），全局代理开启 = 禁用态。</li>
     *   <li>分类栏（→ 总览）：栏内有勾选应用 = 选中态，无勾选 = 未选中态，
     *       栏内无应用或全局代理开启 = 禁用态。</li>
     * </ul>
     * 点击选中项/取消选中、切换栏、勾选变化时都会经由 updateSelectionUi()
     * 重新计算并刷新按钮外观，保证与当前数据同步。
     */
    private void updateSideButtonState(int tabIndex) {
        boolean enabled = isSideButtonEnabled(tabIndex);
        boolean selected = isSideButtonSelected(tabIndex);
        if (tabIndex == TAB_OVERVIEW && overviewSideButtons.length > 0) {
            // 总览栏有两个侧边按钮（→ 代理 / → 不代理），需同时更新
            for (Button b : overviewSideButtons) {
                applySideButtonStyle(b, enabled, selected);
            }
            return;
        }
        Button b = sideButtons[tabIndex];
        if (b == null) {
            return;
        }
        applySideButtonStyle(b, enabled, selected);
        // 系统应用栏的「恢复默认」按钮：存在需要恢复的系统应用时才可用
        if (tabIndex == TAB_SYSTEM && resetDefaultButton != null) {
            boolean resetEnabled = !viewModel.isGlobalProxyEnabled()
                    && viewModel.hasSystemAppsNeedingReset();
            applySideButtonStyle(resetDefaultButton, resetEnabled, resetEnabled);
        }
    }

    /**
     * 判断某个栏的侧边按钮当前是否处于"选中态"（有可操作的目标应用）。
     * 总览栏看多选集合，分类栏看当前栏的勾选应用。
     */
    private boolean isSideButtonSelected(int tabIndex) {
        if (tabIndex == TAB_OVERVIEW) {
            return !viewModel.getSelection().isEmpty();
        }
        return hasCheckedItems(tabIndex);
    }

    /** 当前栏（二/三/四栏）是否有被勾选（checked）的应用。 */
    private boolean hasCheckedItems(int tabIndex) {
        for (AppClassificationViewModel.AppItem item : getCurrentItems(tabIndex)) {
            if (viewModel.isChecked(item.packageName)) {
                return true;
            }
        }
        return false;
    }

    /**
     * 应用单个侧边按钮的三态样式（背景色 + 文字色 + 按下态/焦点态）。
     *
     * <p>状态优先级：禁用 > 选中 > 未选中。
     * 按下态（pressed）与焦点态（focused）通过 StateListDrawable 叠加实现：
     * 按下时背景加深、文字变暗；获得焦点时叠加一圈主题色描边。
     */
    private void applySideButtonStyle(Button b, boolean enabled, boolean selected) {
        if (b == null) {
            return;
        }
        b.setEnabled(enabled);
        int baseColor = (Integer) b.getTag();
        b.setBackgroundDrawable(buildSideButtonBackground(baseColor, enabled, selected));
        b.setTextColor(buildSideButtonTextColor(enabled, selected));
    }

    /** 构建侧边按钮的三态背景（含按下态/焦点态叠加层）。 */
    private android.graphics.drawable.Drawable buildSideButtonBackground(int baseColor, boolean enabled, boolean selected) {
        int normalColor;
        if (!enabled) {
            normalColor = SIDE_BTN_DISABLED_BG;
        } else if (selected) {
            normalColor = baseColor;
        } else {
            normalColor = SIDE_BTN_UNSELECTED_BG;
        }
        GradientDrawable normal = makeSideButtonDrawable(normalColor, 0);
        if (!enabled) {
            // 禁用态无交互反馈，直接返回静态背景
            return normal;
        }
        // 按下态：背景加深（与白色按 25% 混合模拟变暗）
        GradientDrawable pressed = makeSideButtonDrawable(mixWithWhite(normalColor, 0.25f), 0);
        // 焦点态：原色背景 + 主题色描边（键盘/方向键导航时可见）
        GradientDrawable focused = makeSideButtonDrawable(normalColor, dp(2));
        StateListDrawable states = new StateListDrawable();
        states.addState(new int[]{android.R.attr.state_pressed}, pressed);
        states.addState(new int[]{android.R.attr.state_focused}, focused);
        states.addState(new int[]{}, normal);
        return states;
    }

    /** 构建侧边按钮的三态文字颜色（StateListDrawable 形式，按下/焦点态文字变暗）。 */
    private ColorStateList buildSideButtonTextColor(boolean enabled, boolean selected) {
        int normalColor;
        if (!enabled) {
            normalColor = SIDE_BTN_DISABLED_TEXT;
        } else if (selected) {
            normalColor = Color.WHITE;
        } else {
            normalColor = SIDE_BTN_UNSELECTED_TEXT;
        }
        int pressedColor = mixWithWhite(normalColor, 0.25f);
        return new ColorStateList(
                new int[][]{
                        new int[]{android.R.attr.state_pressed},
                        new int[]{android.R.attr.state_focused},
                        new int[]{},
                },
                new int[]{pressedColor, normalColor, normalColor});
    }

    /** 创建圆角胶囊背景；strokeColorPx > 0 时叠加一圈描边（用于焦点态）。 */
    private GradientDrawable makeSideButtonDrawable(int color, int strokeColorPx) {
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(20));
        bg.setColor(color);
        if (strokeColorPx > 0) {
            bg.setStroke(dp(2), Color.parseColor(TAB_ACTIVE_COLOR));
        }
        return bg;
    }

    /** 把颜色与白色按 ratio 混合（ratio=0.25 即向白色靠 25%，用于模拟按下变暗）。 */
    private int mixWithWhite(int color, float ratio) {
        int r = (int) (Color.red(color) + (255 - Color.red(color)) * ratio);
        int g = (int) (Color.green(color) + (255 - Color.green(color)) * ratio);
        int b = (int) (Color.blue(color) + (255 - Color.blue(color)) * ratio);
        return Color.rgb(r, g, b);
    }

    // ------------------------------------------------------------------
    // 列表适配器
    // ------------------------------------------------------------------

    /** 列表行视图持有者：缓存子视图引用与当前 position，避免 findViewById 与复用错位。 */
    private static class RowHolder {
        final CheckBox cb;
        final TextView name;
        final TextView pkg;
        final TextView sysTag;
        int position;

        RowHolder(CheckBox cb, TextView name, TextView pkg, TextView sysTag) {
            this.cb = cb;
            this.name = name;
            this.pkg = pkg;
            this.sysTag = sysTag;
        }
    }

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
            RowHolder holder;
            LinearLayout row;
            if (convertView instanceof LinearLayout) {
                row = (LinearLayout) convertView;
                holder = (RowHolder) row.getTag();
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
                // 关键修复：CheckBox 默认 clickable=true，会拦截触摸事件，
                // 导致 ListView 的 OnItemClickListener 永远不触发（点击被 CheckBox 消费）。
                // 必须同时禁用 clickable 与 focusable，确保点击事件落到 ListView 行级。
                cb.setClickable(false);
                cb.setFocusable(false);
                cb.setLongClickable(false);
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

                holder = new RowHolder(cb, name, pkg, sysTag);
                row.setTag(holder);

                // 行级点击：点击整行任意位置（包括复选框区域）都触发选中切换。
                // 由于 CheckBox 已禁用点击，事件会落到行视图；这里显式处理，
                // 避免依赖 ListView 的 OnItemClickListener（某些 ROM 上可能不触发）。
                // 注意：position 是 getView 的参数，ListView 复用 convertView 时
                // 必须用 holder.position 保存最新 position，否则点击会操作到错误的行。
                row.setOnClickListener(v -> {
                    RowHolder h = (RowHolder) ((LinearLayout) v).getTag();
                    int pos = h.position;
                    if (tabIndex == TAB_OVERVIEW) {
                        toggleSelection(tabIndex, pos);
                    } else {
                        toggleChecked(tabIndex, pos);
                    }
                });
                row.setOnLongClickListener(v -> {
                    RowHolder h = (RowHolder) ((LinearLayout) v).getTag();
                    showLongPressMenu(tabIndex, h.position);
                    return true;
                });
            }

            // 每次 getView 都刷新 holder 的 position（ListView 复用 convertView 时
            // position 会变化，必须刷新，否则点击会操作到错误的行）
            holder.position = position;

            AppClassificationViewModel.AppItem item = items.get(position);
            CheckBox cb = holder.cb;
            TextView name = holder.name;
            TextView pkg = holder.pkg;
            TextView sysTag = holder.sysTag;

            // 按勾选状态区分两种文本显示策略：
            // - 未勾选：固定宽度、单行省略号截断（overflow hidden），不撑宽容器；
            // - 已勾选：自动换行完整展示超长包名，行高随内容自适应增长。
            // 总览栏：复选框 = 多选选中状态（selection 集合）；
            // 分类栏：复选框 = 勾选状态（纯内存临时状态，不做持久化）。
            boolean checked = tabIndex == TAB_OVERVIEW
                    ? viewModel.getSelection().contains(item.packageName)
                    : viewModel.isChecked(item.packageName);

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
                // 总览栏：复选框表示"已选中待分流"（多选选中状态）
                cb.setChecked(checked);
                if (item.whitelisted) {
                    // 白名单应用：浅蓝底色标识"已在白名单"（与勾选态无关，
                    // 与分类栏的白名单底色显示逻辑一致）
                    row.setBackgroundColor(Color.parseColor("#E3F2FD"));
                } else {
                    row.setBackgroundColor(checked ? Color.parseColor("#EDE7F6") : Color.WHITE);
                }
            } else {
                // 分类栏：复选框只表示"勾选状态"（临时选中，与白名单无关）。
                // 白名单应用仅以浅蓝底色标识（whitelisted 独立于分类与勾选，
                // 任何移动都不清除），复选框不反映白名单状态。
                cb.setChecked(checked);
                if (item.whitelisted) {
                    // 白名单应用：浅蓝底色标识"已在白名单"（与勾选态无关）
                    row.setBackgroundColor(Color.parseColor("#E3F2FD"));
                } else {
                    row.setBackgroundColor(checked ? Color.parseColor("#E8F5E9") : Color.WHITE);
                }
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
        if (position < 0 || position >= adapters[tabIndex].getCount()) {
            return;
        }
        AppClassificationViewModel.AppItem item = adapters[tabIndex].getItem(position);
        // 修复：必须通过 ViewModel 的方法操作内部真实 selection 集合。
        // 此前直接修改 getSelection() 返回的防御性副本，导致选中状态永远不生效。
        viewModel.toggleSelection(item.packageName);
        updateSelectionUi();
        adapters[tabIndex].notifyDataSetChanged();
    }

    private void toggleChecked(int tabIndex, int position) {
        if (position < 0 || position >= adapters[tabIndex].getCount()) {
            return;
        }
        AppClassificationViewModel.AppItem item = adapters[tabIndex].getItem(position);
        viewModel.toggleChecked(item.packageName);
        // ViewModel 会回调 onStateChanged 刷新全部栏
    }

    /**
     * 「全选」/「反选」按钮：作用于当前栏。
     *
     * <p>反选语义（无条件成立，与本栏初始勾选数量无关）：对当前栏内每一个应用行，
     * 把其勾选/选中状态逐个取反——原来勾选的变为不勾选，原来不勾选的变为勾选。
     * 无论初始是全选、部分选中还是零个勾选，点击一次后都得到与之前完全互补的
     * 选择结果，并与底层数据源（ViewModel 的 checkedPackages / selection 集合）一致。
     *
     * <p>总览栏操作的是多选选中状态（selection 集合），分类栏操作的是勾选状态
     * （checkedPackages 集合）；两者修改后都通过 onStateChanged 回调刷新列表。
     */
    private void onToggleSelectAll(boolean selectAll) {
        int tab = currentTab;
        List<String> pkgs = new ArrayList<>();
        for (AppClassificationViewModel.AppItem item : getCurrentItems(tab)) {
            pkgs.add(item.packageName);
        }
        if (tab == TAB_OVERVIEW) {
            if (selectAll) {
                viewModel.toggleSelectAll(pkgs, true);
            } else {
                // 反选：逐个取反总览栏的选中状态（toggleSelectAll(false) 只会清空，
                // 不是取反，因此必须走 invertSelectionForTab）
                viewModel.invertSelectionForTab(pkgs);
            }
            // 总览栏的 selection 变化不经过 recomputeAndEmit，需手动刷新列表与 UI
            adapters[tab].notifyDataSetChanged();
        } else {
            // 分类栏的全选/反选作用于勾选状态
            if (selectAll) {
                viewModel.setCheckedBatch(pkgs, true);
            } else {
                // 反选：逐个取反分类栏的勾选状态（setCheckedBatch(false) 只会清空，
                // 不是取反，因此必须走 invertCheckedForTab）
                viewModel.invertCheckedForTab(pkgs);
            }
        }
        updateSelectionUi();
    }

    /**
     * 移动选中应用到目标分类（总览栏分流按钮 / 分类栏「→ 总览」按钮）。
     *
     * <p>白名单持久化语义：任何分类移动（包括移回总览 UNCLASSIFIED）都保留
     * checked 与 whitelisted 状态——白名单独立于分类，只有用户通过「应用白名单」
     * 按钮显式设置/取消时才改变。因此撤销只需恢复旧分类，无需还原勾选/白名单。
     */
    private void onMoveSelection(AppClassificationStore.Category category) {
        if (category == AppClassificationStore.Category.UNCLASSIFIED
                && currentTab != TAB_OVERVIEW) {
            // 分类栏「→ 总览」：仅移动当前栏已勾选的应用（与总览栏分流按钮逻辑一致）
            List<String> checked = new ArrayList<>();
            for (AppClassificationViewModel.AppItem item : getCurrentItems(currentTab)) {
                if (viewModel.isChecked(item.packageName)) {
                    checked.add(item.packageName);
                }
            }
            if (checked.isEmpty()) {
                showToast("请先勾选要移回总览的应用");
                return;
            }
            movePackagesToOverview(checked);
            return;
        }
        Set<String> sel = viewModel.getSelection();
        if (sel.isEmpty()) {
            showToast("请先在总览栏勾选要分流的应用");
            return;
        }
        List<String> pkgs = new ArrayList<>(sel);

        // 记录移动前每个应用的分类，用于撤销（白名单/勾选状态由 Store 保留，无需还原）
        final Map<String, AppClassificationStore.Category> oldCategories = new HashMap<>();
        AppClassificationStore store = AppClassificationStore.getInstance(this);
        for (String pkg : pkgs) {
            AppClassificationStore.AppRecord rec = store.getRecord(pkg);
            oldCategories.put(pkg, rec != null ? rec.category : AppClassificationStore.Category.UNCLASSIFIED);
        }

        viewModel.assignToCategory(pkgs, category);
        // 移动完成后彻底重置多选状态：取消所有复选框勾选、清空已选应用集合，
        // 保证列表刷新后 UI 状态与底层数据模型一致，避免重复处理同一批应用。
        viewModel.clearSelection();
        viewModel.clearChecked();
        updateSelectionUi();

        final List<String> movedPkgs = pkgs;
        showSnackbar("已移动 " + pkgs.size() + " 个应用", () -> {
            // 撤销：把每个应用恢复到它移动前的分类。
            // 白名单与勾选状态独立于分类，移动时已被 Store 保留，撤销无需额外还原。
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

    /**
     * 把指定应用移回总览栏（分类栏「→ 总览」按钮使用）。
     * 移回总览只改变分类，保留 checked 与 whitelisted 状态；
     * Snackbar 撤销只需恢复旧分类。
     */
    private void movePackagesToOverview(List<String> pkgs) {
        if (pkgs == null || pkgs.isEmpty()) {
            return;
        }
        final Map<String, AppClassificationStore.Category> oldCategories = new HashMap<>();
        AppClassificationStore store = AppClassificationStore.getInstance(this);
        for (String pkg : pkgs) {
            AppClassificationStore.AppRecord rec = store.getRecord(pkg);
            oldCategories.put(pkg, rec != null ? rec.category : AppClassificationStore.Category.UNCLASSIFIED);
        }

        viewModel.moveToOverview(pkgs);
        // 移动完成后彻底重置多选状态：取消所有复选框勾选、清空已选应用集合，
        // 保证列表刷新后 UI 状态与底层数据模型一致，避免重复处理同一批应用。
        viewModel.clearSelection();
        viewModel.clearChecked();
        updateSelectionUi();

        final List<String> movedPkgs = pkgs;
        showSnackbar("已移回总览 " + pkgs.size() + " 个应用", () -> {
            // 撤销：恢复旧分类（白名单/勾选状态由 Store 保留，无需还原）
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

    /**
     * 「恢复默认」按钮：把所有系统应用移回「系统应用」栏。
     *
     * <p>判定依据为扫描缓存中 system=true 的应用集合；分类统一重置为 SYSTEM，
     * 勾选与白名单状态保留（白名单独立于分类，任何移动都不清除）。
     * 分类互斥：重置后系统应用只出现在「系统应用」栏，不再出现在总览栏
     * （各分栏显示严格由分类推导，见 {@link AppClassificationViewModel}）。
     * 操作前弹确认对话框，操作后提供 Snackbar 撤销（恢复每个应用移动前的分类）。
     */
    private void onResetSystemDefaults() {
        if (!viewModel.hasSystemAppsNeedingReset()) {
            showToast("所有系统应用已在「系统应用」栏");
            return;
        }
        new android.app.AlertDialog.Builder(this)
                .setTitle("恢复默认")
                .setMessage("把所有系统应用移回「系统应用」栏？勾选与白名单状态将保留。")
                .setPositiveButton("恢复", (dialog, which) -> performResetSystemDefaults())
                .setNegativeButton("取消", null)
                .show();
    }

    private void performResetSystemDefaults() {
        // 记录移动前每个系统应用的分类，用于撤销。
        // 白名单与勾选状态独立于分类，移动时已被 Store 保留，撤销无需额外还原。
        final Map<String, AppClassificationStore.Category> oldCategories = new HashMap<>();
        AppClassificationStore store = AppClassificationStore.getInstance(this);
        // 收集所有 system=true 的应用包名（含已在系统应用栏的，撤销时统一还原）。
        // 注意：不能从 state.overview 收集——分类互斥后系统应用只出现在
        // state.systemApps 分栏，总览栏不再包含它们；且扫描缓存中可能存在
        // 尚无快照记录的系统应用。因此直接以扫描缓存（AppScanner 的 system 标志）
        // 为准收集，与 viewModel.resetSystemAppsToDefault() 的判定依据一致。
        List<String> systemPkgs = new ArrayList<>();
        Map<String, AppScanner.AppEntry> scanInfo = viewModel.getScanInfoCache();
        if (scanInfo != null) {
            for (Map.Entry<String, AppScanner.AppEntry> e : scanInfo.entrySet()) {
                if (e.getValue() != null && e.getValue().system) {
                    systemPkgs.add(e.getKey());
                }
            }
        }
        for (String pkg : systemPkgs) {
            AppClassificationStore.AppRecord rec = store.getRecord(pkg);
            oldCategories.put(pkg, rec != null ? rec.category : AppClassificationStore.Category.UNCLASSIFIED);
        }

        int moved = viewModel.resetSystemAppsToDefault();
        if (moved <= 0) {
            showToast("所有系统应用已在「系统应用」栏");
            return;
        }
        // 移动完成后彻底重置多选状态：取消所有复选框勾选、清空已选应用集合，
        // 保证列表刷新后 UI 状态与底层数据模型一致，避免重复处理同一批应用。
        viewModel.clearSelection();
        viewModel.clearChecked();
        updateSelectionUi();

        final Map<String, AppClassificationStore.Category> snapshot = oldCategories;
        showSnackbar("已恢复 " + moved + " 个系统应用到「系统应用」栏", () -> {
            // 撤销：把每个应用恢复到它移动前的分类（白名单/勾选状态由 Store 保留）
            Map<AppClassificationStore.Category, List<String>> byOldCategory = new HashMap<>();
            for (Map.Entry<String, AppClassificationStore.Category> e : snapshot.entrySet()) {
                byOldCategory.computeIfAbsent(e.getValue(), k -> new ArrayList<>()).add(e.getKey());
            }
            for (Map.Entry<AppClassificationStore.Category, List<String>> e : byOldCategory.entrySet()) {
                viewModel.assignToCategory(e.getValue(), e.getKey());
            }
        });
    }

    /**
     * 「应用白名单」按钮：把当前栏中已勾选的应用加入白名单，未勾选的应用取消白名单。
     * 所有栏同一逻辑（总览栏也适用）：总览栏无勾选应用时点击 = 取消总览栏所有应用的白名单。
     * 白名单独立于分类，任何分类移动都不清除；只有本按钮显式设置/取消。
     *
     * <p>完成后清空当前栏的全部勾选/选中状态：这些勾选已被处理为白名单策略，
     * 不应继续保留为待处理选择。操作可重复点击且结果幂等（白名单成员关系
     * 与点击时刻的勾选状态完全对齐，持久化在 Store 中，切换栏位或重启后仍正确保留）。
     */
    private void onApplyWhitelist() {
        // 收集当前栏的包名列表与勾选集合
        List<AppClassificationViewModel.AppItem> items = getCurrentItems(currentTab);
        List<String> packageNames = new ArrayList<>();
        Set<String> checkedPackages = new HashSet<>();
        for (AppClassificationViewModel.AppItem item : items) {
            packageNames.add(item.packageName);
            boolean checked;
            if (currentTab == TAB_OVERVIEW) {
                // 总览栏：复选框 = 多选选中状态（selection 集合）
                checked = viewModel.getSelection().contains(item.packageName);
            } else {
                // 分类栏：复选框 = 勾选状态（纯内存临时状态，不做持久化）
                checked = viewModel.isChecked(item.packageName);
            }
            if (checked) {
                checkedPackages.add(item.packageName);
            }
        }
        if (packageNames.isEmpty()) {
            showToast("当前栏没有应用");
            return;
        }
        // 应用白名单：当前栏已勾选 → 加入白名单；未勾选 → 取消白名单
        // （双向同步：白名单成员关系与点击时刻的勾选状态完全对齐，而非只做单向添加）
        viewModel.applyWhitelistForTab(packageNames, checkedPackages);
        // 清空当前栏的全部勾选/选中状态：勾选已被处理为白名单策略，不再保留为待处理选择
        if (currentTab == TAB_OVERVIEW) {
            // 总览栏：清空多选选中状态（selection 集合）
            viewModel.clearSelection();
            adapters[currentTab].notifyDataSetChanged();
        } else {
            // 分类栏：清空勾选状态（checkedPackages 集合）
            viewModel.clearCheckedForTab(packageNames);
        }
        // 把最新白名单推送到 Go 侧（代理层）
        List<String> whitelist = viewModel.applyWhitelist();
        if (viewModel.isGlobalProxyEnabled()) {
            showToast("全局代理已应用（所有应用都将走代理）");
        } else {
            showToast("白名单已应用（" + whitelist.size() + " 个应用）");
        }
    }

    private void showLongPressMenu(int tabIndex, int position) {
        if (position < 0 || position >= adapters[tabIndex].getCount()) {
            return;
        }
        AppClassificationViewModel.AppItem item = adapters[tabIndex].getItem(position);
        String[] options;
        if (tabIndex == TAB_OVERVIEW) {
            options = new String[]{"移入「需要代理」", "移入「不需要代理」", "切换选择"};
        } else {
            options = new String[]{"移回总览", viewModel.isChecked(item.packageName) ? "取消勾选" : "勾选"};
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
                    // 移回总览只改变分类，保留 checked 与 whitelisted 状态
                    // （白名单独立于分类，任何移动都不清除），撤销只需恢复旧分类。
                    final AppClassificationStore.Category oldCategory;
                    AppClassificationStore store = AppClassificationStore.getInstance(this);
                    AppClassificationStore.AppRecord rec = store.getRecord(item.packageName);
                    oldCategory = rec != null ? rec.category : AppClassificationStore.Category.UNCLASSIFIED;

                    viewModel.moveToOverview(Collections.singletonList(item.packageName));
                    showSnackbar("已移回总览", () -> {
                        // 撤销：恢复旧分类（白名单/勾选状态由 Store 保留，无需还原）
                        viewModel.assignToCategory(Collections.singletonList(item.packageName), oldCategory);
                    });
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
        boolean globalProxy = viewModel.isGlobalProxyEnabled();

        if (globalProxy) {
            // 全局代理模式：显示提示信息
            selectionInfo.setText("全局代理模式：所有应用都将走代理");
        } else if (currentTab == TAB_OVERVIEW) {
            selectionInfo.setText(sel.isEmpty() ? "未选择应用" : "已选择 " + sel.size() + " 个应用");
        } else {
            selectionInfo.setText("勾选后点击底部「应用白名单」按钮加入白名单（应用走代理）");
        }

        // 刷新各栏悬浮分流按钮的启用/禁用 + 选中/未选中状态
        for (int i = 0; i < TAB_COUNT; i++) {
            updateSideButtonState(i);
        }
    }

    /** 判断某个栏的悬浮分流按钮当前是否可用。 */
    private boolean isSideButtonEnabled(int tabIndex) {
        if (viewModel.isGlobalProxyEnabled()) {
            return false;
        }
        if (tabIndex == TAB_OVERVIEW) {
            // 总览栏：有选中应用才可分流
            return !viewModel.getSelection().isEmpty();
        }
        // 分类栏「→ 总览」：栏内有勾选应用才可移回（仅移动已勾选的应用）
        return hasCheckedItems(tabIndex);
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
        // 先恢复可见（初始为 INVISIBLE，见 buildUi 中的修复注释），再播放淡入动画
        snackbar.setVisibility(View.VISIBLE);
        snackbar.setAlpha(0f);
        snackbar.setTranslationY(dp(20));
        snackbar.animate().alpha(1f).translationY(0).setDuration(200).start();

        snackbarDismissRunnable = this::dismissSnackbar;
        mainHandler.postDelayed(snackbarDismissRunnable, 4000);
    }

    private void dismissSnackbar() {
        snackbar.animate().alpha(0f).translationY(dp(20)).setDuration(200).withEndAction(() -> {
            snackbarUndo.setVisibility(View.GONE);
            // 动画结束后整体隐藏，避免透明但占位的 snackbar 容器
            // 继续遮挡底部操作栏（「应用白名单」按钮区域）。
            snackbar.setVisibility(View.INVISIBLE);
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