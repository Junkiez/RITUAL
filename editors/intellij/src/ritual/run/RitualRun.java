package ritual.run;

import com.intellij.execution.ExecutionException;
import com.intellij.execution.Executor;
import com.intellij.execution.configurations.CommandLineState;
import com.intellij.execution.configurations.ConfigurationFactory;
import com.intellij.execution.configurations.GeneralCommandLine;
import com.intellij.execution.configurations.LocatableConfigurationBase;
import com.intellij.execution.configurations.LocatableRunConfigurationOptions;
import com.intellij.execution.configurations.RunProfileState;
import com.intellij.execution.configurations.RuntimeConfigurationError;
import com.intellij.execution.filters.RegexpFilter;
import com.intellij.execution.process.KillableProcessHandler;
import com.intellij.execution.process.ProcessHandler;
import com.intellij.execution.process.ProcessTerminatedListener;
import com.intellij.execution.runners.ExecutionEnvironment;
import com.intellij.openapi.components.StoredProperty;
import com.intellij.openapi.fileChooser.FileChooserDescriptorFactory;
import com.intellij.openapi.options.SettingsEditor;
import com.intellij.openapi.project.Project;
import com.intellij.openapi.ui.TextFieldWithBrowseButton;
import com.intellij.ui.components.JBTextField;
import com.intellij.util.execution.ParametersListUtil;
import com.intellij.util.ui.FormBuilder;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.util.Objects;
import javax.swing.JComponent;
import ritual.RitualProgram;

/** "ritual run" with a file. */
public final class RitualRun extends LocatableConfigurationBase<RitualRun.Options> {
  RitualRun(Project project, ConfigurationFactory factory, String name) {
    super(project, factory, name);
  }

  /** What is saved with the project: IntelliJ finds it by the getters and setters. */
  public static final class Options extends LocatableRunConfigurationOptions {
    private final StoredProperty<String> file = string("").provideDelegate(this, "file");
    private final StoredProperty<String> arguments = string("").provideDelegate(this, "arguments");
    private final StoredProperty<String> compiler = string("").provideDelegate(this, "compiler");

    public String getFile() { return file.getValue(this); }
    public void setFile(String path) { file.setValue(this, path); }
    public String getArguments() { return arguments.getValue(this); }
    public void setArguments(String text) { arguments.setValue(this, text); }
    public String getCompiler() { return compiler.getValue(this); }
    public void setCompiler(String path) { compiler.setValue(this, path); }
  }

  private static String orEmpty(String s) { return Objects.requireNonNullElse(s, ""); }

  @Override protected Options getOptions() { return (Options) super.getOptions(); }

  public String getFile() { return orEmpty(getOptions().getFile()); }
  public void setFile(String path) { getOptions().setFile(path); }
  public String getArguments() { return orEmpty(getOptions().getArguments()); }
  public void setArguments(String text) { getOptions().setArguments(text); }
  public String getCompiler() { return orEmpty(getOptions().getCompiler()); }
  public void setCompiler(String path) { getOptions().setCompiler(path); }

  @Override public String suggestedName() { return new File(getFile()).getName(); }

  /** The chosen compiler, or the one in the project folder or on the PATH; null if there is none. */
  File findCompiler() {
    if (!getCompiler().isEmpty()) {
      File chosen = new File(getCompiler());
      return chosen.isFile() ? chosen : null;
    }
    return RitualProgram.find(getProject());
  }

  private File compiler() throws RuntimeConfigurationError {
    File found = findCompiler();
    if (found != null) return found;
    throw new RuntimeConfigurationError(getCompiler().isEmpty()
      ? "The program 'ritual' is neither in the project folder nor on the PATH. Build it with 'go build', or choose it as the compiler"
      : "There is no compiler at " + getCompiler());
  }

  @Override
  public void checkConfiguration() throws RuntimeConfigurationError {
    if (!new File(getFile()).isFile()) throw new RuntimeConfigurationError("Choose a .rit file to run");
    compiler();
  }

  @Override
  public RunProfileState getState(Executor executor, ExecutionEnvironment environment) {
    CommandLineState state = new CommandLineState(environment) {
      @Override
      protected ProcessHandler startProcess() throws ExecutionException {
        GeneralCommandLine command;
        try {
          command = new GeneralCommandLine(compiler().getPath(), "run", getFile());
        } catch (RuntimeConfigurationError e) {
          throw new ExecutionException(e.getLocalizedMessage(), e);
        }
        command.addParameters(ParametersListUtil.parse(getArguments()));
        String base = getProject().getBasePath();
        command.setWorkDirectory(base != null ? base : new File(getFile()).getParent());
        command.setCharset(StandardCharsets.UTF_8);
        ProcessHandler process = new KillableProcessHandler(command);
        ProcessTerminatedListener.attach(process);
        return process;
      }
    };
    // Mistakes begin with their place: C:/moon.rit:3:14: 'x' is not defined
    state.addConsoleFilters(new RegexpFilter(getProject(), RegexpFilter.FILE_PATH_MACROS + ":" + RegexpFilter.LINE_MACROS + ":" + RegexpFilter.COLUMN_MACROS));
    return state;
  }

  @Override
  public SettingsEditor<RitualRun> getConfigurationEditor() {
    return new Editor(getProject());
  }

  private static final class Editor extends SettingsEditor<RitualRun> {
    private final TextFieldWithBrowseButton file = new TextFieldWithBrowseButton(), compiler = new TextFieldWithBrowseButton();
    private final JBTextField arguments = new JBTextField();

    Editor(Project project) {
      file.addBrowseFolderListener(project, FileChooserDescriptorFactory.createSingleFileDescriptor("rit"));
      compiler.addBrowseFolderListener(project, FileChooserDescriptorFactory.singleFile());
      arguments.getEmptyText().setText("-cores 4 -files data");
      ((JBTextField) compiler.getTextField()).getEmptyText().setText("In the project folder or on the PATH");
    }

    @Override
    protected void resetEditorFrom(RitualRun run) {
      file.setText(run.getFile());
      arguments.setText(run.getArguments());
      compiler.setText(run.getCompiler());
    }

    @Override
    protected void applyEditorTo(RitualRun run) {
      run.setFile(file.getText().trim());
      run.setArguments(arguments.getText().trim());
      run.setCompiler(compiler.getText().trim());
    }

    @Override
    protected JComponent createEditor() {
      return FormBuilder.createFormBuilder().addLabeledComponent("File:", file).addLabeledComponent("Options:", arguments)
        .addLabeledComponent("Compiler:", compiler).getPanel();
    }
  }
}
