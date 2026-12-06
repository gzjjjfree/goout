package com.gzjjjfree.goout;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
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
import android.view.MotionEvent;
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
 *
 * <p>四栏结构（手机屏幕小，同一时刻只显示当前栏）：
 * <ol>
 *   <li><b>总览</b>：所有尚未归类的普通应用（系统应用不在此栏）。核心职责是分流：
 *       用户勾选后通过列表右侧的固定按钮（→ 代理 / → 不代理）把应用分配到
 *       第二栏或第三栏；分配后从本栏移出。分类栏右侧另有「→ 总览」按钮可移回。</li>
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
    private static final int TAB_COUNT = 4;

    /** 实例状态保存键：选中应用集合（跨 Activity 重建/进程重启恢复）。 */
    private static final String KEY_STATE_SELECTED = "selected_packages";
    /** 实例状态保存键：当前标签索引。 */
    private static final String KEY_STATE_CURRENT_TAB = "current_tab";

    // ------------------------------------------------------------------
    // 字符串常量（统一维护界面文案，避免硬编码散落在布局代码中）。
    // 说明：本项目 APK 由 Fyne/Go 构建流程注入单个 classes.dex，
    // 无法引入 AndroidX AppCompat，也没有 res/values/strings.xml 资源
    // 编译流程（CI 仅 javac + d8），因此用 Java 常量集中管理文案；
    // 若未来迁移到标准 Gradle 工程，应把这些常量迁移到
    // res/values/strings.xml（默认中文）与 res/values-en/strings.xml
    // （英文翻译），并改用 getString() 读取。
    // ------------------------------------------------------------------

    /** 总览栏固定按钮：把选中应用分流到「可能代理」栏。 */
    static final String SIDE_BTN_MOVE_TO_PROXY = "→ 代理";
    /** 总览栏固定按钮：把选中应用分流到「不可能代理」栏。 */
    static final String SIDE_BTN_MOVE_TO_NO_PROXY = "→ 不代理";
    /** 上述按钮的无障碍描述（TalkBack 朗读），与按钮文案语义一致。 */
    static final String SIDE_BTN_MOVE_TO_PROXY_DESC = "分流到可能代理";
    static final String SIDE_BTN_MOVE_TO_NO_PROXY_DESC = "分流到不可能代理";
    /** 分类栏固定按钮：把本栏应用移回总览。 */
    static final String SIDE_BTN_MOVE_TO_OVERVIEW = "→ 总览";
    static final String SIDE_BTN_MOVE_TO_OVERVIEW_DESC = "移回总览";
    /** 顶部返回按钮的无障碍描述。 */
    static final String BACK_BUTTON_DESC = "返回上一级";

    /** 仿 Fyne AppTabs 配色：选中蓝色 / 未选中灰色 / 底部指示条。 */
    private static final String TAB_ACTIVE_COLOR = "#1976D2";
    private static final String TAB_INACTIVE_COLOR = "#757575";
    private static final String TAB_INDICATOR_COLOR = "#1976D2";

    /**
     * 侧边分流按钮配色（与 Fyne 主界面按钮风格一致）：
     * 默认 = 基色；按下 = 加深；选中 = 高亮蓝 + 白字；禁用 = 灰底灰字。
     * 所有状态均显式指定背景与文字颜色，避免依赖主题默认样式
     * （主题默认背景在部分设备上为纯黑，导致白字不可见）。
     */
    private static final String SIDE_BTN_DEFAULT_COLOR = "#1976D2";
    private static final String SIDE_BTN_PRESSED_COLOR = "#0D47A1";
    private static final String SIDE_BTN_SELECTED_COLOR = "#42A5F5";
    private static final String SIDE_BTN_DISABLED_COLOR = "#BDBDBD";
    private static final String SIDE_BTN_DISABLED_TEXT_COLOR = "#757575";
    private static final String SIDE_BTN_TEXT_COLOR = "#FFFFFF";
    /** 侧边按钮选中态文字色（与选中背景保持高对比）。 */
    private static final String SIDE_BTN_SELECTED_TEXT_COLOR = "#FFFFFF";
    /** 侧边按钮按下态文字色。 */
    private static final String SIDE_BTN_PRESSED_TEXT_COLOR = "#FFFFFF";
    /** 侧边按钮默认态文字色。 */
    private static final String SIDE_BTN_DEFAULT_TEXT_COLOR = "#FFFFFF";
    /** 侧边按钮焦点态描边色（无障碍：键盘/TalkBack 焦点可见）。 */
    private static final String SIDE_BTN_FOCUS_STROKE_COLOR = "#FFC107";
    /** 侧边按钮焦点态描边宽度（dp）。 */
    private static final int SIDE_BTN_FOCUS_STROKE_WIDTH_DP = 2;
    /** 侧边按钮按下态背景加深比例（0.8 = 20% 变暗）。 */
    private static final float SIDE_BTN_PRESSED_DARKEN = 0.8f;
    /** 侧边按钮选中态背景提亮比例（1.15 = 15% 变亮）。 */
    private static final float SIDE_BTN_SELECTED_BRIGHTEN = 1.15f;
    /** 侧边按钮禁用态背景色（灰）。 */
    private static final int SIDE_BTN_DISABLED_BG = Color.parseColor(SIDE_BTN_DISABLED_COLOR);
    /** 侧边按钮禁用态文字色（灰）。 */
    private static final int SIDE_BTN_DISABLED_TEXT = Color.parseColor(SIDE_BTN_DISABLED_TEXT_COLOR);
    /** 侧边按钮选中态文字色（白）。 */
    private static final int SIDE_BTN_SELECTED_TEXT = Color.parseColor(SIDE_BTN_SELECTED_TEXT_COLOR);
    /** 侧边按钮按下态文字色（白）。 */
    private static final int SIDE_BTN_PRESSED_TEXT = Color.parseColor(SIDE_BTN_PRESSED_TEXT_COLOR);
    /** 侧边按钮默认态文字色（白）。 */
    private static final int SIDE_BTN_DEFAULT_TEXT = Color.parseColor(SIDE_BTN_DEFAULT_TEXT_COLOR);
    /** 侧边按钮焦点态描边色（琥珀色，高对比）。 */
    private static final int SIDE_BTN_FOCUS_STROKE = Color.parseColor(SIDE_BTN_FOCUS_STROKE_COLOR);
    /** 侧边按钮焦点态描边宽度（px，构造时按 dp 换算）。 */
    private int sideBtnFocusStrokePx = 0;
    /** 侧边按钮按下态背景加深系数（构造时初始化）。 */
    private float sideBtnPressedDarken = SIDE_BTN_PRESSED_DARKEN;
    /** 侧边按钮选中态背景提亮系数（构造时初始化）。 */
    private float sideBtnSelectedBrighten = SIDE_BTN_SELECTED_BRIGHTEN;
    /** 侧边按钮按下态背景色缓存（按基色计算，避免重复分配）。 */
    private final java.util.Map<Integer, Integer> sideBtnPressedBgCache = new HashMap<>();
    /** 侧边按钮选中态背景色缓存（按基色计算，避免重复分配）。 */
    private final java.util.Map<Integer, Integer> sideBtnSelectedBgCache = new HashMap<>();
    /** 侧边按钮按下态文字色缓存（按基色计算，避免重复分配）。 */
    private final java.util.Map<Integer, Integer> sideBtnPressedTextCache = new HashMap<>();
    /** 侧边按钮选中态文字色缓存（按基色计算，避免重复分配）。 */
    private final java.util.Map<Integer, Integer> sideBtnSelectedTextCache = new HashMap<>();
    /** 侧边按钮默认态文字色缓存（按基色计算，避免重复分配）。 */
    private final java.util.Map<Integer, Integer> sideBtnDefaultTextCache = new HashMap<>();

    private AppClassificationViewModel viewModel;
    /** 当前选中的标签索引（替代原 TabHost.getCurrentTab()）。初始化为 -1 表示尚未选中任何标签。 */
    private int currentTab = -1;
    /** 待切换的标签索引（onCreate 恢复状态时使用，buildUi 完成后应用）。-1 表示无待切换标签。 */
    private int pendingTab = -1;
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

    // 右侧固定分流按钮（总览栏：→ 代理 / → 不代理；分类栏：→ 总览）
    private Button[] sideButtons = new Button[TAB_COUNT];
    /** 总览栏有两个侧边按钮（→ 代理 / → 不代理），禁用状态需同时更新。 */
    private Button[] overviewSideButtons = new Button[0];
    private LinearLayout[] sideButtonColumns = new LinearLayout[TAB_COUNT];
    private LinearLayout[] tabContentRows = new LinearLayout[TAB_COUNT];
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
        // 恢复上次会话的选中应用（跨 Activity 重建/进程重启保持选中状态）
        if (savedInstanceState != null) {
            restoreSelection(savedInstanceState);
        }
        // 冷启动首次进入时，ViewModel 扫描是异步的：先按当前（可能为空的）快照
        // 立即刷新一次 UI，保证「应用白名单」按钮等控件在数据加载完成前就有
        // 正确的背景/文字对比度（显式样式，不依赖主题默认值），随后扫描完成
        // 回调 onStateChanged 再刷新一次（徽标计数、列表、按钮状态）。
        refreshAllUi();
        viewModel.refresh();
    }

    /** 保存选中应用集合与当前标签（Activity 重建/进程重启时恢复）。 */
    @Override
    protected void onSaveInstanceState(Bundle outState) {
        super.onSaveInstanceState(outState);
        outState.putStringArrayList(KEY_STATE_SELECTED,
                new ArrayList<>(viewModel.getSelection()));
        outState.putInt(KEY_STATE_CURRENT_TAB, currentTab);
    }

    /** 从 savedInstanceState 恢复选中应用与当前标签。 */
    private void restoreSelection(Bundle savedInstanceState) {
        ArrayList<String> pkgs = savedInstanceState.getStringArrayList(KEY_STATE_SELECTED);
        if (pkgs != null && !pkgs.isEmpty()) {
            viewModel.restoreSelection(pkgs);
        }
        int tab = savedInstanceState.getInt(KEY_STATE_CURRENT_TAB, -1);
        if (tab >= 0 && tab < TAB_COUNT) {
            pendingTab = tab;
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
        subtitle.setText("勾选 = 进入代理白名单。第三栏「不可能进入代理」指用户判断该应用无需代理，" +
                "但勾选同样表示放行；未勾选 = 不处理。");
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
        addTab(TAB_MAYBE_PROXY, "可能代理", buildCategoryTab(TAB_MAYBE_PROXY));
        addTab(TAB_NEVER_PROXY, "不可能代理", buildCategoryTab(TAB_NEVER_PROXY));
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

        // 把 snackbar 加到内容层之上（用 FrameLayout 包裹 root）
        FrameLayout contentRoot = new FrameLayout(this);
        contentRoot.addView(root, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        contentRoot.addView(snackbarContainer, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM));
        setContentView(contentRoot);

        // 初始显示第一栏并刷新标签样式；若存在待恢复的标签（Activity 重建），
        // 则切换到恢复的标签，保证用户离开时的栏位在返回后保持一致。
        switchTab(pendingTab >= 0 ? pendingTab : TAB_OVERVIEW);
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
        // 切换标签后刷新各栏右侧按钮状态（选中态/可用态随当前栏变化）
        refreshSideButtons();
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

    /**
     * 刷新全部栏的右侧分流按钮状态（启用/禁用 + 选中态）。
     * 切换标签、选中应用、移动应用后调用，保证按钮外观与数据同步。
     */
    private void refreshSideButtons() {
        for (int i = 0; i < TAB_COUNT; i++) {
            updateSideButtonState(i, isSideButtonEnabled(i));
        }
    }

    /**
     * 统一刷新全部 UI：四栏列表 + 计数徽标 + 空状态 + 侧边按钮状态 + 选中态。
     * 所有计数统一从 ViewModel 的同一份分类快照（UiState）实时计算，
     * 保证 tab 数字与实际列表数量一致（包括数量为 0 时显示 "0"）。
     */
    private void refreshAllUi() {
        AppClassificationViewModel.UiState state = viewModel.getLastState();
        if (state == null) {
            return;
        }
        setTabItems(TAB_OVERVIEW, state.overview);
        setTabItems(TAB_MAYBE_PROXY, state.maybeProxy);
        setTabItems(TAB_NEVER_PROXY, state.neverProxy);
        setTabItems(TAB_SYSTEM, state.systemApps);
        updateTabCounts(state);
        updateEmptyStates(state);
        updateSelectionUi();
    }

    /** 从同一份分类快照统一计算并刷新四个 tab 的计数徽标（唯一计数来源）。 */
    private void updateTabCounts(AppClassificationViewModel.UiState state) {
        updateBadge(TAB_OVERVIEW, state.countOverview());
        updateBadge(TAB_MAYBE_PROXY, state.countMaybeProxy());
        updateBadge(TAB_NEVER_PROXY, state.countNeverProxy());
        updateBadge(TAB_SYSTEM, state.countSystemApps());
    }

    /** 根据快照刷新四栏空状态提示。 */
    private void updateEmptyStates(AppClassificationViewModel.UiState state) {
        updateEmptyState(TAB_OVERVIEW, state.overview.isEmpty());
        updateEmptyState(TAB_MAYBE_PROXY, state.maybeProxy.isEmpty());
        updateEmptyState(TAB_NEVER_PROXY, state.neverProxy.isEmpty());
        updateEmptyState(TAB_SYSTEM, state.systemApps.isEmpty());
    }

    /** 第一栏：总览（带分流操作提示 + 右侧固定分流按钮）。 */
    private View buildOverviewTab() {
        LinearLayout container = new LinearLayout(this);
        container.setOrientation(LinearLayout.VERTICAL);

        container.addView(buildSearchBar(TAB_OVERVIEW));

        // 操作提示
        TextView hint = new TextView(this);
        hint.setText("勾选应用后，用右侧按钮分流到「代理」或「不代理」。未分类的应用不会进入代理。");
        hint.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        hint.setTextColor(Color.parseColor("#888888"));
        hint.setPadding(dp(16), dp(4), dp(16), dp(4));
        container.addView(hint, lpMatchWrap());

        // 内容行：左侧列表（可滚动）+ 右侧固定按钮列（不随列表滚动）
        LinearLayout contentRow = new LinearLayout(this);
        contentRow.setOrientation(LinearLayout.HORIZONTAL);
        contentRow.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));
        tabContentRows[TAB_OVERVIEW] = contentRow;

        FrameLayout listContainer = new FrameLayout(this);
        listContainer.setLayoutParams(new LinearLayout.LayoutParams(
                0, ViewGroup.LayoutParams.MATCH_PARENT, 1f));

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

        contentRow.addView(listContainer);

        // 右侧固定按钮列：→ 代理 / → 不代理（竖向排列，位置固定）
        // 文案通过字符串常量统一维护（见类顶部 SIDE_BTN_* 常量），
        // 不硬编码在布局代码中；contentDescription 同步设置，供 TalkBack 朗读。
        LinearLayout sideColumn = new LinearLayout(this);
        sideColumn.setOrientation(LinearLayout.VERTICAL);
        sideColumn.setGravity(Gravity.TOP | Gravity.END);
        sideColumn.setPadding(dp(4), dp(8), dp(8), dp(8));
        sideButtonColumns[TAB_OVERVIEW] = sideColumn;

        Button btnMaybe = makeSideButton(SIDE_BTN_MOVE_TO_PROXY, Color.parseColor("#9C6ADE"));
        btnMaybe.setContentDescription(SIDE_BTN_MOVE_TO_PROXY_DESC);
        btnMaybe.setOnClickListener(v -> onMoveSelection(AppClassificationStore.Category.MAYBE_PROXY));
        attachSideButtonStateListeners(btnMaybe);
        sideButtons[TAB_OVERVIEW] = btnMaybe;
        sideColumn.addView(btnMaybe, sideBtnLp());

        Button btnNever = makeSideButton(SIDE_BTN_MOVE_TO_NO_PROXY, Color.parseColor("#B26A00"));
        btnNever.setContentDescription(SIDE_BTN_MOVE_TO_NO_PROXY_DESC);
        btnNever.setOnClickListener(v -> onMoveSelection(AppClassificationStore.Category.NEVER_PROXY));
        attachSideButtonStateListeners(btnNever);
        sideColumn.addView(btnNever, sideBtnLp());

        // 记录总览栏的两个侧边按钮，禁用/选中状态需同时更新
        overviewSideButtons = new Button[]{btnMaybe, btnNever};

        contentRow.addView(sideColumn);
        container.addView(contentRow);
        return container;
    }

    /** 第二/三/四栏：分类列表（勾选机制 + 右侧固定「→ 总览」按钮）。 */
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

        // 内容行：左侧列表（可滚动）+ 右侧固定按钮列（不随列表滚动）
        LinearLayout contentRow = new LinearLayout(this);
        contentRow.setOrientation(LinearLayout.HORIZONTAL);
        contentRow.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));
        tabContentRows[tabIndex] = contentRow;

        FrameLayout listContainer = new FrameLayout(this);
        listContainer.setLayoutParams(new LinearLayout.LayoutParams(
                0, ViewGroup.LayoutParams.MATCH_PARENT, 1f));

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

        contentRow.addView(listContainer);

        // 右侧固定按钮列：→ 总览（把本栏应用移回总览）
        LinearLayout sideColumn = new LinearLayout(this);
        sideColumn.setOrientation(LinearLayout.VERTICAL);
        sideColumn.setGravity(Gravity.TOP | Gravity.END);
        sideColumn.setPadding(dp(4), dp(8), dp(8), dp(8));
        sideButtonColumns[tabIndex] = sideColumn;

        Button btnBack = makeSideButton(SIDE_BTN_MOVE_TO_OVERVIEW, Color.parseColor("#757575"));
        btnBack.setContentDescription(SIDE_BTN_MOVE_TO_OVERVIEW_DESC);
        btnBack.setOnClickListener(v -> onMoveSelection(AppClassificationStore.Category.UNCLASSIFIED));
        attachSideButtonStateListeners(btnBack);
        sideButtons[tabIndex] = btnBack;
        sideColumn.addView(btnBack, sideBtnLp());

        contentRow.addView(sideColumn);
        container.addView(contentRow);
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

        // 第二行：分流操作按钮（仅保留「应用白名单」；分流按钮已移至各栏右侧固定区域）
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

    /**
     * 创建底部操作按钮（如「应用白名单」）。
     * 显式设置背景与文字颜色（不依赖主题默认样式），避免部分设备上
     * 主题默认背景为纯黑导致白字不可见（对比度为 0）的问题。
     */
    private Button makeActionButton(String text, int color) {
        Button b = new Button(this);
        b.setText(text);
        b.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        b.setTextColor(Color.WHITE);
        b.setAllCaps(false);
        b.setSingleLine(true);
        b.setMinWidth(0);
        b.setMinHeight(0);
        b.setPadding(dp(10), 0, dp(10), 0);
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(18));
        bg.setColor(color);
        b.setBackground(bg);
        // 显式设置背景色，确保初始状态就有正确的背景与文字对比
        b.setBackgroundColor(color);
        return b;
    }

    private LinearLayout.LayoutParams actionBtnLp() {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                0, dp(40), 1f);
        lp.setMargins(dp(3), 0, dp(3), 0);
        return lp;
    }

    /**
     * 创建右侧固定分流按钮（胶囊形，固定宽度，文案不换行）。
     *
     * <p>样式策略（修复"初始黑底不可读"与"总览按钮无选中态"两个问题）：
     * <ul>
     *   <li>背景与文字颜色全部显式设置（不依赖主题默认样式）——部分设备
     *       主题默认背景为纯黑，导致白字对比度为 0、内容不可见；</li>
     *   <li>状态样式（默认/按下/选中/禁用/焦点）由
     *       {@link #applySideButtonStyle(Button, boolean, boolean)} 统一计算，
     *       选中态 = 高亮蓝背景 + 白字 + 琥珀色描边，与未选中态形成明显差异；</li>
     *   <li>基色存入 tag，供派生色（按下加深/选中提亮）计算与缓存。</li>
     * </ul>
     */
    private Button makeSideButton(String text, int color) {
        Button b = new Button(this);
        b.setText(text);
        b.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
        b.setAllCaps(false);
        b.setSingleLine(true);
        b.setMinWidth(0);
        b.setMinHeight(0);
        b.setPadding(dp(10), 0, dp(10), 0);
        // 基色存入 tag，供状态样式计算派生色（按下加深/选中提亮）
        b.setTag(color);
        // 初始化焦点描边宽度（px）
        sideBtnFocusStrokePx = dp(SIDE_BTN_FOCUS_STROKE_WIDTH_DP);
        // 显式设置初始状态（默认态）：基色背景 + 白字，确保冷启动即可读
        applySideButtonStyle(b, true, false);
        return b;
    }

    /** 右侧固定按钮的布局参数：固定宽度 88dp、高度 40dp、按钮间距 8dp。 */
    private LinearLayout.LayoutParams sideBtnLp() {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                dp(88), dp(40));
        lp.setMargins(0, dp(8), 0, 0);
        return lp;
    }

    /**
     * 窄屏（<360dp）适配：把各栏的右侧竖排按钮列改为列表下方横排。
     * 通过切换 contentRow 的方向与按钮列的 LayoutParams 实现，
     * 按钮本身不重建，仅改变容器布局与按钮的 LayoutParams。
     */
    private void applyNarrowLayoutIfNeeded() {
        boolean narrow = getResources().getDisplayMetrics().widthPixels < narrowThresholdPx;
        if (narrow == narrowLayout) {
            return; // 布局模式未变化，无需重建
        }
        narrowLayout = narrow;
        for (int i = 0; i < TAB_COUNT; i++) {
            LinearLayout row = tabContentRows[i];
            LinearLayout col = sideButtonColumns[i];
            if (row == null || col == null) {
                continue;
            }
            row.setOrientation(narrow ? LinearLayout.VERTICAL : LinearLayout.HORIZONTAL);
            // 移除按钮列，按新模式重新加入
            row.removeView(col);
            if (narrow) {
                // 窄屏：按钮列横排在列表下方，按钮等宽均分
                LinearLayout.LayoutParams colLp = new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
                colLp.setMargins(0, dp(4), 0, dp(4));
                row.addView(col, colLp);
                col.setOrientation(LinearLayout.HORIZONTAL);
                col.setGravity(Gravity.CENTER_HORIZONTAL);
                col.setPadding(dp(8), dp(4), dp(8), dp(4));
                applySideButtonLayouts(col, true);
            } else {
                // 宽屏：按钮列竖排在列表右侧，按钮固定宽度
                LinearLayout.LayoutParams colLp = new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.MATCH_PARENT);
                row.addView(col, colLp);
                col.setOrientation(LinearLayout.VERTICAL);
                col.setGravity(Gravity.TOP | Gravity.END);
                col.setPadding(dp(4), dp(8), dp(8), dp(8));
                applySideButtonLayouts(col, false);
            }
        }
        // 布局切换后刷新按钮启用状态
        for (int i = 0; i < TAB_COUNT; i++) {
            updateSideButtonState(i, isSideButtonEnabled(i));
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
                lp = new LinearLayout.LayoutParams(0, dp(40), 1f);
                lp.setMargins(dp(4), 0, dp(4), 0);
            } else {
                lp = sideBtnLp();
            }
            col.updateViewLayout(child, lp);
        }
    }

    /**
     * 更新某个栏的右侧分流按钮状态（启用/禁用 + 选中态）。
     * 选中态与当前选中的应用数据同步：总览栏按钮在"有选中应用"时显示
     * 高亮选中样式（见 {@link #isSideButtonSelected(int)}）。
     */
    private void updateSideButtonState(int tabIndex, boolean enabled) {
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
    }

    /**
     * 判断某个栏的侧边按钮当前是否处于"选中"视觉状态。
     * 总览栏：有选中应用时，分流按钮（→ 代理 / → 不代理）显示选中态，
     * 表示"当前有选中的应用待分流"；分类栏「→ 总览」：栏内有选中应用时
     * 显示选中态（选中态与当前选中的应用数据保持同步）。
     */
    private boolean isSideButtonSelected(int tabIndex) {
        if (viewModel.isGlobalProxyEnabled()) {
            return false;
        }
        if (tabIndex == TAB_OVERVIEW) {
            // 总览栏：有选中应用时，分流按钮显示选中态
            return !viewModel.getSelection().isEmpty();
        }
        // 分类栏：当前栏有已勾选应用时，「→ 总览」按钮显示选中态
        // （分类栏用 checked 表示"勾选=进入白名单"，与总览栏的 selection 不同）
        return hasCheckedItemsInTab(tabIndex);
    }

    /** 判断当前栏是否有已勾选的应用（用于分类栏「→ 总览」按钮选中态）。 */
    private boolean hasCheckedItemsInTab(int tabIndex) {
        if (tabIndex < 0 || tabIndex >= TAB_COUNT || adapters[tabIndex] == null) {
            return false;
        }
        AppListAdapter adapter = adapters[tabIndex];
        for (int i = 0; i < adapter.getCount(); i++) {
            if (adapter.getItem(i).checked) {
                return true;
            }
        }
        return false;
    }

    /**
     * 应用单个侧边按钮的完整状态样式（背景色 + 文字色 + 焦点描边）。
     * 所有状态均显式指定，不依赖主题默认样式：
     * <ul>
     *   <li>禁用：灰底（#BDBDBD）+ 灰字（#757575），无描边；</li>
     *   <li>选中：高亮蓝（基色提亮 15%）+ 白字 + 琥珀色描边（2dp）；</li>
     *   <li>按下：基色加深 20% + 白字（由 OnTouchListener 触发）；</li>
     *   <li>焦点：琥珀色描边（2dp，无障碍可见）；</li>
     *   <li>默认：基色 + 白字。</li>
     * </ul>
     */
    private void applySideButtonStyle(Button b, boolean enabled, boolean selected) {
        if (b == null) {
            return;
        }
        b.setEnabled(enabled);
        int baseColor = (Integer) b.getTag();
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(20));
        if (!enabled) {
            // 禁用态：灰底灰字，无描边
            bg.setColor(SIDE_BTN_DISABLED_BG);
            b.setTextColor(SIDE_BTN_DISABLED_TEXT);
        } else if (selected) {
            // 选中态：高亮蓝背景 + 白字 + 琥珀色描边
            bg.setColor(getSelectedBgColor(baseColor));
            b.setTextColor(SIDE_BTN_SELECTED_TEXT);
            bg.setStroke(sideBtnFocusStrokePx, SIDE_BTN_FOCUS_STROKE);
        } else {
            // 默认态：基色背景 + 白字
            bg.setColor(baseColor);
            b.setTextColor(SIDE_BTN_DEFAULT_TEXT);
        }
        b.setBackground(bg);
    }

    /** 计算选中态背景色（基色提亮，带缓存）。 */
    private int getSelectedBgColor(int baseColor) {
        Integer cached = sideBtnSelectedBgCache.get(baseColor);
        if (cached != null) {
            return cached;
        }
        int color = brightenColor(baseColor, sideBtnSelectedBrighten);
        sideBtnSelectedBgCache.put(baseColor, color);
        return color;
    }

    /** 计算按下态背景色（基色加深，带缓存）。 */
    private int getPressedBgColor(int baseColor) {
        Integer cached = sideBtnPressedBgCache.get(baseColor);
        if (cached != null) {
            return cached;
        }
        int color = darkenColor(baseColor, sideBtnPressedDarken);
        sideBtnPressedBgCache.put(baseColor, color);
        return color;
    }

    /**
     * 为侧边按钮附加按下/焦点状态监听：
     * <ul>
     *   <li>按下（ACTION_DOWN）：基色加深 20% + 白字，提供即时触觉反馈；</li>
     *   <li>抬起/取消（ACTION_UP/CANCEL）：恢复当前逻辑状态（选中/默认）；</li>
     *   <li>焦点获得/失去：焦点态加琥珀色描边（无障碍），失焦恢复逻辑状态。</li>
     * </ul>
     * 注意：监听器只处理视觉状态，不拦截点击事件（返回 false 让
     * OnClickListener 正常触发）。
     */
    private void attachSideButtonStateListeners(final Button b) {
        b.setOnTouchListener(new View.OnTouchListener() {
            @Override
            public boolean onTouch(View v, MotionEvent event) {
                switch (event.getActionMasked()) {
                    case MotionEvent.ACTION_DOWN:
                        applyPressedStyle(b);
                        break;
                    case MotionEvent.ACTION_UP:
                    case MotionEvent.ACTION_CANCEL:
                        // 恢复逻辑状态（选中/默认），点击事件由 OnClickListener 处理
                        refreshSideButtonState(b);
                        break;
                    default:
                        break;
                }
                return false; // 不消费事件，让点击正常传播
            }
        });
        b.setOnFocusChangeListener(new View.OnFocusChangeListener() {
            @Override
            public void onFocusChange(View v, boolean hasFocus) {
                if (hasFocus) {
                    applyFocusStyle(b);
                } else {
                    refreshSideButtonState(b);
                }
            }
        });
    }

    /** 应用按下态样式（基色加深 + 白字）。 */
    private void applyPressedStyle(Button b) {
        if (b == null || !b.isEnabled()) {
            return;
        }
        int baseColor = (Integer) b.getTag();
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(20));
        bg.setColor(getPressedBgColor(baseColor));
        b.setBackground(bg);
        b.setTextColor(SIDE_BTN_PRESSED_TEXT);
    }

    /** 应用焦点态样式（琥珀色描边 + 当前逻辑状态背景）。 */
    private void applyFocusStyle(Button b) {
        if (b == null || !b.isEnabled()) {
            return;
        }
        boolean selected = isSideButtonSelectedForButton(b);
        int baseColor = (Integer) b.getTag();
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(20));
        bg.setColor(selected ? getSelectedBgColor(baseColor) : baseColor);
        bg.setStroke(sideBtnFocusStrokePx, SIDE_BTN_FOCUS_STROKE);
        b.setBackground(bg);
        b.setTextColor(selected ? SIDE_BTN_SELECTED_TEXT : SIDE_BTN_DEFAULT_TEXT);
    }

    /** 根据按钮 tag 反查其所属栏索引，判断是否处于选中态。 */
    private boolean isSideButtonSelectedForButton(Button b) {
        for (int i = 0; i < TAB_COUNT; i++) {
            if (i == TAB_OVERVIEW && overviewSideButtons.length > 0) {
                for (Button ob : overviewSideButtons) {
                    if (ob == b) {
                        return isSideButtonSelected(i);
                    }
                }
            } else if (sideButtons[i] == b) {
                return isSideButtonSelected(i);
            }
        }
        return false;
    }

    /** 刷新单个按钮的逻辑状态样式（选中/默认/禁用）。 */
    private void refreshSideButtonState(Button b) {
        if (b == null) {
            return;
        }
        boolean enabled = b.isEnabled();
        boolean selected = isSideButtonSelectedForButton(b);
        applySideButtonStyle(b, enabled, selected);
    }

    /** 颜色加深（factor < 1 变暗）。 */
    private static int darkenColor(int color, float factor) {
        int r = Math.max(0, Math.min(255, (int) (Color.red(color) * factor)));
        int g = Math.max(0, Math.min(255, (int) (Color.green(color) * factor)));
        int b = Math.max(0, Math.min(255, (int) (Color.blue(color) * factor)));
        return Color.argb(Color.alpha(color), r, g, b);
    }

    /** 颜色提亮（factor > 1 变亮，向白色混合）。 */
    private static int brightenColor(int color, float factor) {
        int r = (int) (Color.red(color) * factor);
        int g = (int) (Color.green(color) * factor);
        int b = (int) (Color.blue(color) * factor);
        r = Math.max(0, Math.min(255, r));
        g = Math.max(0, Math.min(255, g));
        b = Math.max(0, Math.min(255, b));
        return Color.argb(Color.alpha(color), r, g, b);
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

    private void onToggleSelectAll(boolean selectAll) {
        int tab = currentTab;
        List<String> pkgs = new ArrayList<>();
        for (AppClassificationViewModel.AppItem item : getCurrentItems(tab)) {
            pkgs.add(item.packageName);
        }
        if (tab == TAB_OVERVIEW) {
            viewModel.toggleSelectAll(pkgs, selectAll);
        } else {
            // 分类栏的全选/反选作用于勾选状态
            viewModel.setCheckedBatch(pkgs, selectAll);
        }
        updateSelectionUi();
    }

    /**
     * 处理「→ 代理 / → 不代理 / → 总览」分流按钮点击。
     *
     * <p>核心规则（修复"点击总览把整栏应用全部移走"的问题）：
     * <ul>
     *   <li>只移动<b>当前选中</b>的应用，未选中的应用留在原栏；</li>
     *   <li>分类栏「→ 总览」：把本栏<b>已勾选</b>的应用移回总览；
     *       若本栏没有任何勾选，提示用户先勾选（不再整栏移动）；</li>
     *   <li>总览栏「→ 代理 / → 不代理」：把总览栏<b>已选中</b>的应用分流；
     *       若没有选中，提示用户先勾选；</li>
     *   <li>重复移动：目标分类与当前分类相同的应用会被跳过（幂等）；</li>
     *   <li>移动后清空选中态，各栏列表与 tab 计数立即刷新。</li>
     * </ul>
     */
    private void onMoveSelection(AppClassificationStore.Category category) {
        if (category == AppClassificationStore.Category.UNCLASSIFIED) {
            // 分类栏「→ 总览」：只移动本栏已勾选的应用
            moveCheckedToOverview();
            return;
        }
        // 总览栏「→ 代理 / → 不代理」：只移动总览栏已选中的应用
        Set<String> sel = viewModel.getSelection();
        if (sel.isEmpty()) {
            showToast("请先勾选要分流的应用");
            return;
        }
        List<String> pkgs = new ArrayList<>(sel);
        movePackages(pkgs, category);
    }

    /**
     * 把当前分类栏中<b>已勾选</b>的应用移回总览（分类栏「→ 总览」按钮）。
     * 未勾选的应用留在原栏；本栏无勾选时提示用户。
     */
    private void moveCheckedToOverview() {
        if (currentTab == TAB_OVERVIEW) {
            showToast("请先在总览栏勾选要分流的应用");
            return;
        }
        List<String> checked = new ArrayList<>();
        for (AppClassificationViewModel.AppItem item : getCurrentItems(currentTab)) {
            if (item.checked) {
                checked.add(item.packageName);
            }
        }
        if (checked.isEmpty()) {
            showToast("请先勾选要移回总览的应用");
            return;
        }
        movePackages(checked, AppClassificationStore.Category.UNCLASSIFIED);
    }

    /**
     * 把指定应用移动到目标分类（统一入口，支持撤销）。
     * 以应用自身的分类字段为唯一数据来源；重复移动（目标分类 == 当前分类）
     * 会被 ViewModel 幂等处理；移动后清空选中态并刷新全部 UI。
     */
    private void movePackages(List<String> pkgs, AppClassificationStore.Category category) {
        if (pkgs == null || pkgs.isEmpty()) {
            return;
        }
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
        final String targetName = categoryDisplayName(category);
        showSnackbar("已移动 " + pkgs.size() + " 个应用到「" + targetName + "」", () -> {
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

    /** 分类的中文显示名（用于 Snackbar 提示）。 */
    private static String categoryDisplayName(AppClassificationStore.Category category) {
        switch (category) {
            case UNCLASSIFIED: return "总览";
            case MAYBE_PROXY: return "可能代理";
            case NEVER_PROXY: return "不可能代理";
            case SYSTEM: return "系统应用";
            default: return category.name();
        }
    }

    /**
     * 把指定应用移回总览栏（分类栏「→ 总览」按钮使用）。
     * 委托给统一的 movePackages 入口，保持撤销逻辑一致。
     */
    private void movePackagesToOverview(List<String> pkgs) {
        movePackages(pkgs, AppClassificationStore.Category.UNCLASSIFIED);
    }

    private void onApplyWhitelist() {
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
                    // 统一走 movePackagesToOverview 入口，保持撤销逻辑一致
                    movePackagesToOverview(Collections.singletonList(item.packageName));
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

            // 更新计数徽标（统一从同一份分类快照实时计算）
            updateTabCounts(state);

            // 空状态
            updateEmptyStates(state);

            // 扫描中提示
            if (state.scanning) {
                // 可在标题区显示"加载中..."
            }
            if (state.scanError != null) {
                showToast("加载应用列表失败: " + state.scanError);
            }

            // 刷新选中态 UI（含各栏侧边按钮的启用/禁用/选中状态）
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

    /**
     * 更新某个 tab 的计数徽标。
     * 计数统一从 ViewModel 的同一份分类快照（UiState）实时计算，
     * 保证 tab 数字与实际列表数量一致；数量为 0 时显示 "0"（而非隐藏），
     * 让用户明确知道该栏当前为空。
     */
    private void updateBadge(int tabIndex, int count) {
        TextView badge = countBadges[tabIndex];
        if (badge != null) {
            badge.setText(String.valueOf(count));
            badge.setVisibility(View.VISIBLE);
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

    /**
     * 刷新选中相关 UI：底部选择信息 + 各栏右侧分流按钮的启用/禁用/选中态。
     * 选中状态与当前选中的应用数据保持同步：点击选中、切换选中项、
     * 取消选中、移动应用后都会触发本方法，保证按钮外观即时更新。
     */
    private void updateSelectionUi() {
        Set<String> sel = viewModel.getSelection();
        boolean globalProxy = viewModel.isGlobalProxyEnabled();

        if (globalProxy) {
            // 全局代理模式：显示提示信息
            selectionInfo.setText("全局代理模式：所有应用都将走代理");
        } else if (currentTab == TAB_OVERVIEW) {
            selectionInfo.setText(sel.isEmpty() ? "未选择应用" : "已选择 " + sel.size() + " 个应用");
        } else {
            // 分类栏：显示本栏已勾选数量（勾选 = 进入白名单）
            int checkedCount = 0;
            for (AppClassificationViewModel.AppItem item : getCurrentItems(currentTab)) {
                if (item.checked) {
                    checkedCount++;
                }
            }
            selectionInfo.setText(checkedCount == 0
                    ? "当前栏勾选即进入白名单"
                    : "本栏已勾选 " + checkedCount + " 个应用（勾选 = 进入白名单）");
        }

        // 刷新各栏右侧固定分流按钮的启用/禁用/选中状态
        for (int i = 0; i < TAB_COUNT; i++) {
            updateSideButtonState(i, isSideButtonEnabled(i));
        }
    }

    /**
     * 判断某个栏的右侧分流按钮当前是否可用。
     * 总览栏：有选中应用才可分流；
     * 分类栏「→ 总览」：栏内有已勾选应用才可用（只移动勾选项，不再整栏移动）。
     */
    private boolean isSideButtonEnabled(int tabIndex) {
        if (viewModel.isGlobalProxyEnabled()) {
            return false;
        }
        if (tabIndex == TAB_OVERVIEW) {
            // 总览栏：有选中应用才可分流
            return !viewModel.getSelection().isEmpty();
        }
        // 分类栏「→ 总览」：栏内有已勾选应用才可用
        for (AppClassificationViewModel.AppItem item : getCurrentItems(tabIndex)) {
            if (item.checked) {
                return true;
            }
        }
        return false;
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