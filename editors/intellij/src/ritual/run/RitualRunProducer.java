package ritual.run;

import com.intellij.execution.actions.ConfigurationContext;
import com.intellij.execution.actions.LazyRunConfigurationProducer;
import com.intellij.execution.configurations.ConfigurationFactory;
import com.intellij.execution.configurations.ConfigurationTypeUtil;
import com.intellij.openapi.project.DumbAware;
import com.intellij.openapi.util.Ref;
import com.intellij.openapi.vfs.VirtualFile;
import com.intellij.psi.PsiElement;
import ritual.RitualFileType;

/** Offers to run the file that is open or selected, also while IntelliJ still reads the project (DumbAware). */
public final class RitualRunProducer extends LazyRunConfigurationProducer<RitualRun> implements DumbAware {
  @Override
  public ConfigurationFactory getConfigurationFactory() {
    return ConfigurationTypeUtil.findConfigurationType(RitualRunType.class);
  }

  private static String path(ConfigurationContext context) {
    var place = context.getLocation();
    VirtualFile file = place == null ? null : place.getVirtualFile();
    return file != null && file.isInLocalFileSystem() && file.getFileType() == RitualFileType.INSTANCE ? file.getPath() : null;
  }

  @Override
  protected boolean setupConfigurationFromContext(RitualRun run, ConfigurationContext context, Ref<PsiElement> source) {
    String path = path(context);
    if (path == null) return false;
    run.setFile(path);
    run.setGeneratedName();
    return true;
  }

  @Override
  public boolean isConfigurationFromContext(RitualRun run, ConfigurationContext context) {
    return run.getFile().equals(path(context));
  }
}
