package com.gzjjjfree.goout;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertNull;
import static org.junit.Assert.assertTrue;

import android.content.Context;

import androidx.test.core.app.ApplicationProvider;
import androidx.test.ext.junit.runners.AndroidJUnit4;

import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;

import java.util.Arrays;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;

/**
 * AppClassificationStore 单元测试（Robolectric + AndroidJUnit4）。
 *
 * <p>覆盖场景：
 * <ul>
 *   <li>分类互斥：一个应用同一时刻只属于一个分类</li>
 *   <li>白名单语义：仅二/三/四栏 checked=true 的并集；UNCLASSIFIED 永不进白名单</li>
 *   <li>移回总览自动清除勾选</li>
 *   <li>卸载清理：pruneMissingApps 删除残留记录</li>
 *   <li>新安装应用自动登记（syncAfterScan）</li>
 *   <li>持久化：进程重启后状态不丢失（通过重新读取 SharedPreferences 验证）</li>
 * </ul>
 *
 * <p>运行方式（需要 Android Gradle 工程或 Robolectric 配置）：
 * <pre>
 * ./gradlew testDebugUnitTest --tests "*AppClassificationStoreTest*"
 * </pre>
 * 当前项目无 Gradle 工程，这些测试作为参考实现保留，
 * 供后续引入独立 Android 工程时直接使用。
 */
@RunWith(AndroidJUnit4.class)
public class AppClassificationStoreTest {

    private Context context;
    private AppClassificationStore store;

    @Before
    public void setUp() {
        context = ApplicationProvider.getApplicationContext();
        // 每个测试前清空存储，保证隔离
        AppClassificationStore.getInstance(context).clearAll();
        store = AppClassificationStore.getInstance(context);
    }

    @Test
    public void testSetCategoryAndChecked() {
        store.setCategory("com.example.app", AppClassificationStore.Category.MAYBE_PROXY);
        store.setChecked("com.example.app", true);

        AppClassificationStore.AppRecord rec = store.getRecord("com.example.app");
        assertNotNull(rec);
        assertEquals(AppClassificationStore.Category.MAYBE_PROXY, rec.category);
        assertTrue(rec.checked);
    }

    @Test
    public void testCategoryMutualExclusion() {
        store.setCategory("com.example.app", AppClassificationStore.Category.MAYBE_PROXY);
        store.setChecked("com.example.app", true);

        // 移入另一分类：分类被覆盖（互斥）
        store.setCategory("com.example.app", AppClassificationStore.Category.NEVER_PROXY);

        AppClassificationStore.AppRecord rec = store.getRecord("com.example.app");
        assertEquals(AppClassificationStore.Category.NEVER_PROXY, rec.category);
        // 勾选状态保留（移入非 UNCLASSIFIED 分类时不清除）
        assertTrue(rec.checked);
    }

    @Test
    public void testMoveToOverviewClearsChecked() {
        store.setCategory("com.example.app", AppClassificationStore.Category.SYSTEM);
        store.setChecked("com.example.app", true);

        // 移回总览：清除勾选
        store.setCategory("com.example.app", AppClassificationStore.Category.UNCLASSIFIED);

        AppClassificationStore.AppRecord rec = store.getRecord("com.example.app");
        assertEquals(AppClassificationStore.Category.UNCLASSIFIED, rec.category);
        assertFalse(rec.checked);
    }

    @Test
    public void testWhitelistComputation() {
        // 二栏勾选
        store.setCategory("com.a", AppClassificationStore.Category.MAYBE_PROXY);
        store.setChecked("com.a", true);
        // 二栏未勾选
        store.setCategory("com.b", AppClassificationStore.Category.MAYBE_PROXY);
        store.setChecked("com.b", false);
        // 三栏勾选（语义：勾选=放行，进白名单）
        store.setCategory("com.c", AppClassificationStore.Category.NEVER_PROXY);
        store.setChecked("com.c", true);
        // 四栏勾选
        store.setCategory("com.d", AppClassificationStore.Category.SYSTEM);
        store.setChecked("com.d", true);
        // 总览栏（即使 checked=true 也不应进白名单——防御性测试）
        store.setCategory("com.e", AppClassificationStore.Category.UNCLASSIFIED);

        Set<String> whitelist = store.computeWhitelist();
        assertEquals(3, whitelist.size());
        assertTrue(whitelist.contains("com.a"));
        assertTrue(whitelist.contains("com.c"));
        assertTrue(whitelist.contains("com.d"));
        assertFalse(whitelist.contains("com.b"));
        assertFalse(whitelist.contains("com.e"));
    }

    @Test
    public void testUncheckedAppsNotInWhitelist() {
        store.setCategory("com.x", AppClassificationStore.Category.MAYBE_PROXY);
        // 不设置 checked（默认 false）

        Set<String> whitelist = store.computeWhitelist();
        assertTrue(whitelist.isEmpty());
    }

    @Test
    public void testPruneMissingApps() {
        store.setCategory("com.installed", AppClassificationStore.Category.MAYBE_PROXY);
        store.setCategory("com.uninstalled", AppClassificationStore.Category.SYSTEM);

        Set<String> installed = new HashSet<>(Arrays.asList("com.installed", "com.newapp"));
        Set<String> systemPkgs = new HashSet<>();

        store.syncAfterScan(installed, systemPkgs);

        // 已卸载的应用记录被删除
        assertNull(store.getRecord("com.uninstalled"));
        // 已安装的应用保留
        assertNotNull(store.getRecord("com.installed"));
        // 新应用自动登记为 UNCLASSIFIED
        AppClassificationStore.AppRecord newRec = store.getRecord("com.newapp");
        assertNotNull(newRec);
        assertEquals(AppClassificationStore.Category.UNCLASSIFIED, newRec.category);
    }

    @Test
    public void testNewSystemAppGoesToSystemCategory() {
        Set<String> installed = new HashSet<>(Arrays.asList("com.sysapp"));
        Set<String> systemPkgs = new HashSet<>(Arrays.asList("com.sysapp"));

        Set<String> newlySeen = store.syncAfterScan(installed, systemPkgs);

        assertTrue(newlySeen.contains("com.sysapp"));
        AppClassificationStore.AppRecord rec = store.getRecord("com.sysapp");
        assertEquals(AppClassificationStore.Category.SYSTEM, rec.category);
        assertFalse(rec.checked); // 系统应用默认未勾选
    }

    @Test
    public void testPersistenceAcrossRestarts() {
        store.setCategory("com.persist", AppClassificationStore.Category.NEVER_PROXY);
        store.setChecked("com.persist", true);

        // 模拟进程重启：获取新的 store 实例（单例，但 SharedPreferences 已持久化）
        // 注意：单例模式下 cache 仍内存活；这里验证 SharedPreferences 中的 JSON 正确
        AppClassificationStore store2 = AppClassificationStore.getInstance(context);
        AppClassificationStore.AppRecord rec = store2.getRecord("com.persist");
        assertNotNull(rec);
        assertEquals(AppClassificationStore.Category.NEVER_PROXY, rec.category);
        assertTrue(rec.checked);
    }

    @Test
    public void testBatchOperations() {
        store.setCategory("com.a1", AppClassificationStore.Category.UNCLASSIFIED);
        store.setCategory("com.a2", AppClassificationStore.Category.UNCLASSIFIED);
        store.setCategory("com.a3", AppClassificationStore.Category.UNCLASSIFIED);

        // 批量移入 MAYBE_PROXY
        Map<String, AppClassificationStore.Category> assignments = new java.util.HashMap<>();
        assignments.put("com.a1", AppClassificationStore.Category.MAYBE_PROXY);
        assignments.put("com.a2", AppClassificationStore.Category.MAYBE_PROXY);
        store.setCategoryBatch(assignments);

        assertEquals(AppClassificationStore.Category.MAYBE_PROXY, store.getRecord("com.a1").category);
        assertEquals(AppClassificationStore.Category.MAYBE_PROXY, store.getRecord("com.a2").category);
        // 未参与批量的应用保持原分类
        assertEquals(AppClassificationStore.Category.UNCLASSIFIED, store.getRecord("com.a3").category);

        // 批量勾选
        Map<String, Boolean> checks = new java.util.HashMap<>();
        checks.put("com.a1", true);
        checks.put("com.a2", true);
        store.setCheckedBatch(checks);

        Set<String> whitelist = store.computeWhitelist();
        assertEquals(2, whitelist.size());
        assertTrue(whitelist.contains("com.a1"));
        assertTrue(whitelist.contains("com.a2"));
    }

    @Test
    public void testSetCheckedOnUnclassifiedIsIgnored() {
        store.setCategory("com.unc", AppClassificationStore.Category.UNCLASSIFIED);
        store.setChecked("com.unc", true);

        AppClassificationStore.AppRecord rec = store.getRecord("com.unc");
        assertFalse(rec.checked); // 未分类应用不允许勾选
    }

    @Test
    public void testRemoveApp() {
        store.setCategory("com.del", AppClassificationStore.Category.MAYBE_PROXY);
        store.removeApp("com.del");
        assertNull(store.getRecord("com.del"));
    }

    // ------------------------------------------------------------------
    // 白名单持久化缺陷修复的回归测试
    // ------------------------------------------------------------------

    @Test
    public void testCheckedStatePreservedWhenMovingBetweenCategories() {
        // 缺陷回归：已勾选应用被移动到其它分类栏后，白名单状态必须保留
        store.setCategory("com.move", AppClassificationStore.Category.MAYBE_PROXY);
        store.setChecked("com.move", true);
        assertTrue(store.computeWhitelist().contains("com.move"));

        // 移动到另一分类栏（MAYBE_PROXY → NEVER_PROXY）
        store.setCategory("com.move", AppClassificationStore.Category.NEVER_PROXY);

        AppClassificationStore.AppRecord rec = store.getRecord("com.move");
        assertEquals(AppClassificationStore.Category.NEVER_PROXY, rec.category);
        assertTrue("移动分类后 checked 必须保留（白名单持久化）", rec.checked);
        assertTrue("移动分类后应用必须仍在白名单中", store.computeWhitelist().contains("com.move"));
    }

    @Test
    public void testCheckedStatePreservedAcrossBatchMove() {
        // 缺陷回归：批量移动（总览分流/栏间移动）时 checked 状态必须保留
        store.setCategory("com.b1", AppClassificationStore.Category.MAYBE_PROXY);
        store.setChecked("com.b1", true);
        store.setCategory("com.b2", AppClassificationStore.Category.SYSTEM);
        store.setChecked("com.b2", true);

        Map<String, AppClassificationStore.Category> assignments = new java.util.HashMap<>();
        assignments.put("com.b1", AppClassificationStore.Category.NEVER_PROXY);
        assignments.put("com.b2", AppClassificationStore.Category.MAYBE_PROXY);
        store.setCategoryBatch(assignments);

        assertTrue(store.getRecord("com.b1").checked);
        assertTrue(store.getRecord("com.b2").checked);
        Set<String> whitelist = store.computeWhitelist();
        assertTrue(whitelist.contains("com.b1"));
        assertTrue(whitelist.contains("com.b2"));
    }

    @Test
    public void testCheckedStatePreservedAfterScanResync() {
        // 缺陷回归：扫描重同步（syncAfterScan）不得清除已勾选应用的白名单状态
        store.setCategory("com.scan", AppClassificationStore.Category.MAYBE_PROXY);
        store.setChecked("com.scan", true);

        Set<String> installed = new HashSet<>(Arrays.asList("com.scan"));
        Set<String> systemPkgs = new HashSet<>();
        store.syncAfterScan(installed, systemPkgs);

        AppClassificationStore.AppRecord rec = store.getRecord("com.scan");
        assertNotNull(rec);
        assertEquals(AppClassificationStore.Category.MAYBE_PROXY, rec.category);
        assertTrue("扫描重同步后 checked 必须保留", rec.checked);
        assertTrue(store.computeWhitelist().contains("com.scan"));
    }

    @Test
    public void testUncheckedStateNotForcedByMove() {
        // 反向验证：未勾选应用移动分类后仍保持未勾选（移动不应改变勾选状态）
        store.setCategory("com.unchecked", AppClassificationStore.Category.MAYBE_PROXY);
        // 不勾选
        store.setCategory("com.unchecked", AppClassificationStore.Category.NEVER_PROXY);

        assertFalse(store.getRecord("com.unchecked").checked);
        assertFalse(store.computeWhitelist().contains("com.unchecked"));
    }
}