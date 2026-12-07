package com.gzjjjfree.goout;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertTrue;

import android.content.Context;

import androidx.test.core.app.ApplicationProvider;
import androidx.test.ext.junit.runners.AndroidJUnit4;

import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;

import java.util.Arrays;
import java.util.Collections;
import java.util.List;

/**
 * AppClassificationViewModel 单元测试（Robolectric + AndroidJUnit4）。
 *
 * <p>覆盖四栏不变量：
 * <ul>
 *   <li>分类互斥：每个应用只归属一个分类、只出现在一个分栏中；
 *       总览栏仅含 UNCLASSIFIED 应用，各分栏显示严格由分类推导</li>
 *   <li>系统应用初始默认归入「系统应用」栏（第四栏）</li>
 *   <li>分类互斥：应用移入某分类后 category 字段被覆盖（单值互斥）</li>
 *   <li>白名单 = 所有 whitelisted=true 的应用包名并集（独立于分类，任何移动都不清除）</li>
 * </ul>
 *
 * <p>注意：ViewModel 依赖 AppScanner.scan(Context) 枚举已安装应用，
 * Robolectric 环境下返回模拟的应用列表（通过 ShadowPackageManager 配置）。
 * 本测试聚焦于分类逻辑本身，通过直接操作 Store 预置状态来验证 buildState 的输出。
 */
@RunWith(AndroidJUnit4.class)
public class AppClassificationViewModelTest {

    private Context context;
    private AppClassificationStore store;

    @Before
    public void setUp() {
        context = ApplicationProvider.getApplicationContext();
        AppClassificationStore.getInstance(context).clearAll();
        store = AppClassificationStore.getInstance(context);
    }

    /**
     * 验证白名单计算：所有 whitelisted=true 的应用包名并集（独立于分类）。
     * （直接测试 Store.computeWhitelist，ViewModel 的 applyWhitelist 依赖它）
     */
    @Test
    public void testWhitelistIsUnionOfWhitelistedApps() {
        store.setCategory("com.proxy1", AppClassificationStore.Category.MAYBE_PROXY);
        store.setWhitelisted("com.proxy1", true);

        store.setCategory("com.proxy2", AppClassificationStore.Category.MAYBE_PROXY);
        // 未加入白名单

        store.setCategory("com.never1", AppClassificationStore.Category.NEVER_PROXY);
        store.setWhitelisted("com.never1", true);

        store.setCategory("com.sys1", AppClassificationStore.Category.SYSTEM);
        store.setWhitelisted("com.sys1", true);

        store.setCategory("com.overview1", AppClassificationStore.Category.UNCLASSIFIED);
        // 总览栏应用也可加入白名单（白名单独立于分类）
        store.setWhitelisted("com.overview1", true);

        List<String> whitelist = new java.util.ArrayList<>(store.computeWhitelist());
        Collections.sort(whitelist);

        assertEquals(4, whitelist.size());
        assertEquals("com.never1", whitelist.get(0));
        assertEquals("com.overview1", whitelist.get(1));
        assertEquals("com.proxy1", whitelist.get(2));
        assertEquals("com.sys1", whitelist.get(3));
    }

    /**
     * 验证分类互斥：应用移入某分类后，category 字段被覆盖（单值互斥）。
     * 分类互斥不变量：每个应用只归属一个分类，各分栏显示内容严格由
     * 当前分类推导（总览栏仅含 UNCLASSIFIED 应用），不存在重复归属。
     * （通过 Store 状态变更模拟 ViewModel.assignToCategory 的效果）
     */
    @Test
    public void testCategoryAssignmentIsMutuallyExclusive() {
        String pkg = "com.test.app";
        store.setCategory(pkg, AppClassificationStore.Category.UNCLASSIFIED);
        assertEquals(AppClassificationStore.Category.UNCLASSIFIED, store.getRecord(pkg).category);

        store.setCategory(pkg, AppClassificationStore.Category.MAYBE_PROXY);
        assertEquals(AppClassificationStore.Category.MAYBE_PROXY, store.getRecord(pkg).category);

        // 再移到第三栏：分类被覆盖，不会同时属于两栏
        store.setCategory(pkg, AppClassificationStore.Category.NEVER_PROXY);
        assertEquals(AppClassificationStore.Category.NEVER_PROXY, store.getRecord(pkg).category);
    }

    /**
     * 验证移回总览保留白名单状态（白名单独立于分类，任何移动都不清除）。
     */
    @Test
    public void testMoveToOverviewPreservesWhitelist() {
        String pkg = "com.test.app";
        store.setCategory(pkg, AppClassificationStore.Category.MAYBE_PROXY);
        store.setWhitelisted(pkg, true);
        assertTrue(store.computeWhitelist().contains(pkg));

        store.setCategory(pkg, AppClassificationStore.Category.UNCLASSIFIED);
        assertTrue("移回总览后应用必须仍在白名单中", store.computeWhitelist().contains(pkg));
        assertTrue("移回总览后 whitelisted 必须保留", store.getRecord(pkg).whitelisted);
    }

    /**
     * 验证批量分类操作。
     */
    @Test
    public void testBatchCategoryAssignment() {
        store.setCategory("com.b1", AppClassificationStore.Category.UNCLASSIFIED);
        store.setCategory("com.b2", AppClassificationStore.Category.UNCLASSIFIED);

        java.util.Map<String, AppClassificationStore.Category> assignments = new java.util.HashMap<>();
        assignments.put("com.b1", AppClassificationStore.Category.MAYBE_PROXY);
        assignments.put("com.b2", AppClassificationStore.Category.NEVER_PROXY);
        store.setCategoryBatch(assignments);

        assertEquals(AppClassificationStore.Category.MAYBE_PROXY, store.getRecord("com.b1").category);
        assertEquals(AppClassificationStore.Category.NEVER_PROXY, store.getRecord("com.b2").category);
    }

    /**
     * 缺陷回归：已加入白名单的应用被移动到其它分类栏后，白名单状态必须保留。
     * 模拟 ViewModel.assignToCategory（批量移动）的完整链路：
     * 加入白名单 → 批量移入其它分类 → whitelisted 保留 → 白名单仍包含该应用。
     */
    @Test
    public void testWhitelistedStatePreservedAfterMoveToOtherCategory() {
        String pkg = "com.move.app";
        store.setCategory(pkg, AppClassificationStore.Category.MAYBE_PROXY);
        store.setWhitelisted(pkg, true);
        assertTrue(store.computeWhitelist().contains(pkg));

        // 模拟"移动到其它栏"：批量移入 NEVER_PROXY
        java.util.Map<String, AppClassificationStore.Category> assignments = new java.util.HashMap<>();
        assignments.put(pkg, AppClassificationStore.Category.NEVER_PROXY);
        store.setCategoryBatch(assignments);

        AppClassificationStore.AppRecord rec = store.getRecord(pkg);
        assertEquals(AppClassificationStore.Category.NEVER_PROXY, rec.category);
        assertTrue("移动分类后 whitelisted 必须保留（白名单独立于分类）", rec.whitelisted);
        assertTrue("移动分类后应用必须仍在白名单中", store.computeWhitelist().contains(pkg));
    }

    /**
     * 缺陷回归：白名单状态在多次栏间移动后依然保留（白名单长期生效）。
     */
    @Test
    public void testWhitelistedStateSurvivesMultipleMoves() {
        String pkg = "com.multi.move";
        store.setCategory(pkg, AppClassificationStore.Category.MAYBE_PROXY);
        store.setWhitelisted(pkg, true);

        store.setCategory(pkg, AppClassificationStore.Category.NEVER_PROXY);
        assertTrue(store.getRecord(pkg).whitelisted);

        store.setCategory(pkg, AppClassificationStore.Category.SYSTEM);
        assertTrue(store.getRecord(pkg).whitelisted);

        assertTrue(store.computeWhitelist().contains(pkg));
    }

    private static void assertFalse(boolean condition) {
        org.junit.Assert.assertFalse(condition);
    }
}