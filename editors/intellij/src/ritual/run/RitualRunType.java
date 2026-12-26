package ritual.run;

import com.intellij.execution.configurations.RunConfigurationOptions;
import com.intellij.execution.configurations.RunConfiguration;
import com.intellij.execution.configurations.SimpleConfigurationType;
import com.intellij.openapi.components.BaseState;
import com.intellij.openapi.project.Project;
import com.intellij.openapi.util.NotNullLazyValue;
import ritual.RitualFileType;

public final class RitualRunType extends SimpleConfigurationType {
  public RitualRunType() {
    super("RitualRun", "Ritual", "Runs a Ritual program", NotNullLazyValue.createValue(() -> RitualFileType.ICON));
  }

  @Override
  public RunConfiguration createTemplateConfiguration(Project project) {
    return new RitualRun(project, this, "Ritual");
  }

  @Override
  public Class<? extends BaseState> getOptionsClass() {
    return RitualRun.Options.class;
  }
}
