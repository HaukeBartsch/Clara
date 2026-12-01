# Clara - clinical study management system

A research electronic data capture system for clinical studies (web-based platform to collect project data)
 - projects are secured with tokens that map to user accounts
 - a user account has permissions (authorization) and authenticates against an OAuth2 server
 - if the OAuth2 server is unavailable or the login fails, the system falls back to up to three configured LDAP servers, queried in sequence
 - a user account may have a single token (uuid) that grants permissions to a project based on the user accounts roles and permissions 
 - permissions include "view", "change", "add", "export all", "export anonymized" for records in a project
 - a project has a unique project name, information about ethics approval (REK-number), start and end date and a list of roles and users. A project is created based on the following information:

```
agreed-to-end-user-contract
    true
ProjectName
    EMIT-23
ParticipantNames
    0001_01
EventNames
    01, 02, 03
Organization (OTHER, VEST, HBE, SUS, FOR, FON, UIB, UIS, HVL, NAT EU)
    OTHER
Name-of-PI
    Lars Akslen
Email-of-PI
    lars.akslen@uib.no
Data-Manager
    Lars Akslen
Email-of-DM
    lars.akslen@uib.no
REK
    2017/2180
REK-START
    2018-01-01
REK-END
    2043-01-01
end-provision (delete or anonymize)
    delete
option-radiology
    false
option-pathology
    false
option-pathology-type
    DICOM
option-redcap-only
    false
option-data-collection-from-home
    false
OtherUsers

```

 - a project role is a collection of permissions. Role "data-manager" has permissions to change the project structure, role "data-entry" cannot change the project structure but can enter/change records, role "controller" can see the project structure but cannot change records. Additional roles can be created with a mixture of permissions (import/export/tools).
 - the project structure is organized by (study-)arms. An arm has its own records but may share instruments with other records in the same project. An arm also has its own event list and instrument by event mapping.
 - An instrument is a collection of fields. Each field is described by a data dictionary entry with a unique name (lower-case alphanumeric with underscores, after 26 characters you get a warning), a field label (question, description) and a field type.  A field name is unique in a project. Here is an example csv file that contains a pr2mask instrument description with all fields (data dictionary format).

```
"Variable / Field Name","Form Name","Section Header","Field Type","Field Label","Choices, Calculations, OR Slider Labels","Field Note","Text Validation Type OR Show Slider Number","Text Validation Min","Text Validation Max",Identifier?,"Branching Logic (Show field only if...)","Required Field?","Custom Alignment","Question Number (surveys only)","Matrix Group Name","Matrix Ranking?","Field Annotation"
physical_size,pr2mask,,text,"Physical size",,,,,,,,,,,,,
region_number,pr2mask,,text,"Region number",,,,,,,,,,,,,
boundingbox,pr2mask,,text,"Bounding box information for the regions of interest",,,,,,,,,,,,,
principal_axes,pr2mask,,text,"Principal axes",,,,,,,,,,,,,
centroid,pr2mask,,text,Centroid,,,,,,,,,,,,,
elongation,pr2mask,,text,Elongation,,,,,,,,,,,,,
flatness,pr2mask,,text,Flatness,,,,,,,,,,,,,
roundness,pr2mask,,text,Roundness,,,,,,,,,,,,,
perimeter,pr2mask,,text,Perimeter,,,,,,,,,,,,,
feret_diameter,pr2mask,,text,"Feret diameter",,,,,,,,,,,,,
number_of_pixel,pr2mask,,text,"Number of pixel",,,,,,,,,,,,,
image_intensity_max,pr2mask,,text,"Image intensity maximum",,,,,,,,,,,,,
image_intensity_min,pr2mask,,text,"Image intensity minimum",,,,,,,,,,,,,
image_intensity_mean,pr2mask,,text,"Image intensity mean",,,,,,,,,,,,,
image_intensity_median,pr2mask,,text,"Image intensity median",,,,,,,,,,,,,
image_intensity_stdev,pr2mask,,text,"Image intensity standard deviation",,,,,,,,,,,,,
image_intensity_sum,pr2mask,,text,"Sum of image intensities",,,,,,,,,,,,,
image_intensity_q1,pr2mask,,text,"Image intensity Q1",,,,,,,,,,,,,
image_intensity_q3,pr2mask,,text,"Image intensity Q3",,,,,,,,,,,,,
equivalent_spherical_radius,pr2mask,,text,"Equivalent spherical radius",,,,,,,,,,,,,
equivalent_elliptical_radius,pr2mask,,text,"Equivalent elliptical radius",,,,,,,,,,,,,
equivalent_spherical_perimeter,pr2mask,,text,"Equivalent spherical perimeter",,,,,,,,,,,,,
equivalent_ellipsoid_diameter,pr2mask,,text,"Equivalent ellipsoid diameter",,,,,,,,,,,,,
pixel_on_border,pr2mask,,text,"Pixel on border",,,,,,,,,,,,,
principal_moments,pr2mask,,text,"Principal moments",,,,,,,,,,,,,
perimeter_on_border,pr2mask,,text,"Perimeter on border",,,,,,,,,,,,,
perimeter_on_border_ratio,pr2mask,,text,"Perimeter on border ratio",,,,,,,,,,,,,
tex_cluster_prominence_00,pr2mask,,text,"Texture cluster prominence 0",,,,,,,,,,,,,
tex_cluster_prominence_01,pr2mask,,text,"Texture cluster prominence 1",,,,,,,,,,,,,
tex_cluster_prominence_02,pr2mask,,text,"Texture cluster prominence 2",,,,,,,,,,,,,
tex_cluster_prominence_03,pr2mask,,text,"Texture cluster prominence 3",,,,,,,,,,,,,
tex_cluster_prominence_04,pr2mask,,text,"Texture cluster prominence 4",,,,,,,,,,,,,
tex_cluster_prominence_05,pr2mask,,text,"Texture cluster prominence 5",,,,,,,,,,,,,
tex_cluster_prominence_06,pr2mask,,text,"Texture cluster prominence 6",,,,,,,,,,,,,
tex_cluster_prominence_07,pr2mask,,text,"Texture cluster prominence 7",,,,,,,,,,,,,
tex_cluster_prominence_08,pr2mask,,text,"Texture cluster prominence 8",,,,,,,,,,,,,
tex_cluster_prominence_09,pr2mask,,text,"Texture cluster prominence 9",,,,,,,,,,,,,
tex_cluster_prominence_10,pr2mask,,text,"Texture cluster prominence 10",,,,,,,,,,,,,
tex_cluster_prominence_11,pr2mask,,text,"Texture cluster prominence 11",,,,,,,,,,,,,
tex_cluster_prominence_12,pr2mask,,text,"Texture cluster prominence 12",,,,,,,,,,,,,
tex_cluster_shade_00,pr2mask,,text,"Texture cluster shade 0",,,,,,,,,,,,,
tex_cluster_shade_01,pr2mask,,text,"Texture cluster shade 1",,,,,,,,,,,,,
tex_cluster_shade_02,pr2mask,,text,"Texture cluster shade 2",,,,,,,,,,,,,
tex_cluster_shade_03,pr2mask,,text,"Texture cluster shade 3",,,,,,,,,,,,,
tex_cluster_shade_04,pr2mask,,text,"Texture cluster shade 4",,,,,,,,,,,,,
tex_cluster_shade_05,pr2mask,,text,"Texture cluster shade 5",,,,,,,,,,,,,
tex_cluster_shade_06,pr2mask,,text,"Texture cluster shade 6",,,,,,,,,,,,,
tex_cluster_shade_07,pr2mask,,text,"Texture cluster shade 7",,,,,,,,,,,,,
tex_cluster_shade_08,pr2mask,,text,"Texture cluster shade 8",,,,,,,,,,,,,
tex_cluster_shade_09,pr2mask,,text,"Texture cluster shade 9",,,,,,,,,,,,,
tex_cluster_shade_10,pr2mask,,text,"Texture cluster shade 10",,,,,,,,,,,,,
tex_cluster_shade_11,pr2mask,,text,"Texture cluster shade 11",,,,,,,,,,,,,
tex_cluster_shade_12,pr2mask,,text,"Texture cluster shade 12",,,,,,,,,,,,,
tex_correlation_00,pr2mask,,text,"Texture correlation 0",,,,,,,,,,,,,
tex_correlation_01,pr2mask,,text,"Texture correlation 1",,,,,,,,,,,,,
tex_correlation_02,pr2mask,,text,"Texture correlation 2",,,,,,,,,,,,,
tex_correlation_03,pr2mask,,text,"Texture correlation 3",,,,,,,,,,,,,
tex_correlation_04,pr2mask,,text,"Texture correlation 4",,,,,,,,,,,,,
tex_correlation_05,pr2mask,,text,"Texture correlation 5",,,,,,,,,,,,,
tex_correlation_06,pr2mask,,text,"Texture correlation 6",,,,,,,,,,,,,
tex_correlation_07,pr2mask,,text,"Texture correlation 7",,,,,,,,,,,,,
tex_correlation_08,pr2mask,,text,"Texture correlation 8",,,,,,,,,,,,,
tex_correlation_09,pr2mask,,text,"Texture correlation 9",,,,,,,,,,,,,
tex_correlation_10,pr2mask,,text,"Texture correlation 10",,,,,,,,,,,,,
tex_correlation_11,pr2mask,,text,"Texture correlation 11",,,,,,,,,,,,,
tex_correlation_12,pr2mask,,text,"Texture correlation 12",,,,,,,,,,,,,
tex_energy_00,pr2mask,,text,"Texture energy 0",,,,,,,,,,,,,
tex_energy_01,pr2mask,,text,"Texture energy 1",,,,,,,,,,,,,
tex_energy_02,pr2mask,,text,"Texture energy 2",,,,,,,,,,,,,
tex_energy_03,pr2mask,,text,"Texture energy 3",,,,,,,,,,,,,
tex_energy_04,pr2mask,,text,"Texture energy 4",,,,,,,,,,,,,
tex_energy_05,pr2mask,,text,"Texture energy 5",,,,,,,,,,,,,
tex_energy_06,pr2mask,,text,"Texture energy 6",,,,,,,,,,,,,
tex_energy_07,pr2mask,,text,"Texture energy 7",,,,,,,,,,,,,
tex_energy_08,pr2mask,,text,"Texture energy 8",,,,,,,,,,,,,
tex_energy_09,pr2mask,,text,"Texture energy 9",,,,,,,,,,,,,
tex_energy_10,pr2mask,,text,"Texture energy 10",,,,,,,,,,,,,
tex_energy_11,pr2mask,,text,"Texture energy 11",,,,,,,,,,,,,
tex_energy_12,pr2mask,,text,"Texture energy 12",,,,,,,,,,,,,
tex_entropy_00,pr2mask,,text,"Texture entropy 0",,,,,,,,,,,,,
tex_entropy_01,pr2mask,,text,"Texture entropy 1",,,,,,,,,,,,,
tex_entropy_02,pr2mask,,text,"Texture entropy 2",,,,,,,,,,,,,
tex_entropy_03,pr2mask,,text,"Texture entropy 3",,,,,,,,,,,,,
tex_entropy_04,pr2mask,,text,"Texture entropy 4",,,,,,,,,,,,,
tex_entropy_05,pr2mask,,text,"Texture entropy 5",,,,,,,,,,,,,
tex_entropy_06,pr2mask,,text,"Texture entropy 6",,,,,,,,,,,,,
tex_entropy_07,pr2mask,,text,"Texture entropy 7",,,,,,,,,,,,,
tex_entropy_08,pr2mask,,text,"Texture entropy 8",,,,,,,,,,,,,
tex_entropy_09,pr2mask,,text,"Texture entropy 9",,,,,,,,,,,,,
tex_entropy_10,pr2mask,,text,"Texture entropy 10",,,,,,,,,,,,,
tex_entropy_11,pr2mask,,text,"Texture entropy 11",,,,,,,,,,,,,
tex_entropy_12,pr2mask,,text,"Texture entropy 12",,,,,,,,,,,,,
tex_haralick_correlation_00,pr2mask,,text,"Texture Haralick correlation 0",,,,,,,,,,,,,
tex_haralick_correlation_01,pr2mask,,text,"Texture Haralick correlation 1",,,,,,,,,,,,,
tex_haralick_correlation_02,pr2mask,,text,"Texture Haralick correlation 2",,,,,,,,,,,,,
tex_haralick_correlation_03,pr2mask,,text,"Texture Haralick correlation 3",,,,,,,,,,,,,
tex_haralick_correlation_04,pr2mask,,text,"Texture Haralick correlation 4",,,,,,,,,,,,,
tex_haralick_correlation_05,pr2mask,,text,"Texture Haralick correlation 5",,,,,,,,,,,,,
tex_haralick_correlation_06,pr2mask,,text,"Texture Haralick correlation 6",,,,,,,,,,,,,
tex_haralick_correlation_07,pr2mask,,text,"Texture Haralick correlation 7",,,,,,,,,,,,,
tex_haralick_correlation_08,pr2mask,,text,"Texture Haralick correlation 8",,,,,,,,,,,,,
tex_haralick_correlation_09,pr2mask,,text,"Texture Haralick correlation 9",,,,,,,,,,,,,
tex_haralick_correlation_10,pr2mask,,text,"Texture Haralick correlation 10",,,,,,,,,,,,,
tex_haralick_correlation_11,pr2mask,,text,"Texture Haralick correlation 11",,,,,,,,,,,,,
tex_haralick_correlation_12,pr2mask,,text,"Texture Haralick correlation 12",,,,,,,,,,,,,
tex_inertia_00,pr2mask,,text,"Texture inertia 0",,,,,,,,,,,,,
tex_inertia_01,pr2mask,,text,"Texture inertia 1",,,,,,,,,,,,,
tex_inertia_02,pr2mask,,text,"Texture inertia 2",,,,,,,,,,,,,
tex_inertia_03,pr2mask,,text,"Texture inertia 3",,,,,,,,,,,,,
tex_inertia_04,pr2mask,,text,"Texture inertia 4",,,,,,,,,,,,,
tex_inertia_05,pr2mask,,text,"Texture inertia 5",,,,,,,,,,,,,
tex_inertia_06,pr2mask,,text,"Texture inertia 6",,,,,,,,,,,,,
tex_inertia_07,pr2mask,,text,"Texture inertia 7",,,,,,,,,,,,,
tex_inertia_08,pr2mask,,text,"Texture inertia 8",,,,,,,,,,,,,
tex_inertia_09,pr2mask,,text,"Texture inertia 9",,,,,,,,,,,,,
tex_inertia_10,pr2mask,,text,"Texture inertia 10",,,,,,,,,,,,,
tex_inertia_11,pr2mask,,text,"Texture inertia 11",,,,,,,,,,,,,
tex_inertia_12,pr2mask,,text,"Texture inertia 12",,,,,,,,,,,,,
tex_inverse_difference_moment_00,pr2mask,,text,"Texture inverse difference moment 0",,,,,,,,,,,,,
tex_inverse_difference_moment_01,pr2mask,,text,"Texture inverse difference moment 1",,,,,,,,,,,,,
tex_inverse_difference_moment_02,pr2mask,,text,"Texture inverse difference moment 2",,,,,,,,,,,,,
tex_inverse_difference_moment_03,pr2mask,,text,"Texture inverse difference moment 3",,,,,,,,,,,,,
tex_inverse_difference_moment_04,pr2mask,,text,"Texture inverse difference moment 4",,,,,,,,,,,,,
tex_inverse_difference_moment_05,pr2mask,,text,"Texture inverse difference moment 5",,,,,,,,,,,,,
tex_inverse_difference_moment_06,pr2mask,,text,"Texture inverse difference moment 6",,,,,,,,,,,,,
tex_inverse_difference_moment_07,pr2mask,,text,"Texture inverse difference moment 7",,,,,,,,,,,,,
tex_inverse_difference_moment_08,pr2mask,,text,"Texture inverse difference moment 8",,,,,,,,,,,,,
tex_inverse_difference_moment_09,pr2mask,,text,"Texture inverse difference moment 9",,,,,,,,,,,,,
tex_inverse_difference_moment_10,pr2mask,,text,"Texture inverse difference moment 10",,,,,,,,,,,,,
tex_inverse_difference_moment_11,pr2mask,,text,"Texture inverse difference moment 11",,,,,,,,,,,,,
tex_inverse_difference_moment_12,pr2mask,,text,"Texture inverse difference moment 12",,,,,,,,,,,,,
```

 - A field can be any of the following field types:
   - text: text fields can have validations - integer (min/max), floating point, email address, medical record number (11 digits), date (Y-m-d, m-d-Y, etc.)
   - dropdown (single answer): Choices have a numeric code (value) and a label (text)
   - radio buttons: List of numeric codes and labels, choice is stored as code
   - matrix field: grouped fields under the same description and share the same field types but have different questions (labels). For example the choices might be radio buttons 1..10 in a table with first column a question (like a body part) and a general question above that asks for pain in each body part. The matrix field explains the coding for each choice only once in the table header.
   - description field (only text no values)
   - header field (only text no values for formatted differently)
 - Events are project specific time-points - identified with a label and a unique name as "baseline" and "followup" or "week52". The unique name is created from the label followed by the arm name (_arm_1, _arm_2). An event can have properties such as a period in days after the date of the first (baseline) event in a project (like 7, for seven days after baseline for this participant/record). Add additionally the ability to store information for +- days around the event (-2,+3) as a safe region for data capture for this event. If an instrument is added to an event it becomes active in the project (can be used for data entry). The instrument by event mapping table (checkboxes for each pair of instrument and event) defines the design of a projects arm.


 The preferred way to store the above information is in a few database tables (backend). Records in the data table should contain the identifiers to make a record unique: project_id, record_id, unique_event_name (includes arm information), repeating_instrument (instrument name), repeating_instance_number (numeric int starting with 1), field_name (lowercase alphanum with underscores), value (a very long string/binary value). Adding a new field to an existing project would not change the data table layout. Adding a new project would not change the data table layout. Add indices to make it fast to lookup all values for one project and all values for one record_id. It should not be possible to add in the same project, event, repeating_instrument, repeating_instance_number and field a second value.

Information about projects, arms, instruments inside projects, the full data dictionary (fields by instrument by project) should be stored in separate tables.

The above data model should be setup using SQL statements that create or alter an existing database. Support only SQL feature that exist in current versions of MariaDB.
SQLite is supported as the development database, while production runs on MariaDB. SQL statements shall target features common to both databases, with documented exceptions for MariaDB-only features (e.g. audit table partitioning).


# Endpoints used by Fiona

Use a clean-room design for the whole development and duplicate the functional interface.

Implement an API endpoint using golang and OpenAPI with Swagger that support calls from the research information system like:

```
    $data = array(
        'token' => $token_DataTransferProject,
        'content' => 'record',
        'format' => 'json',
        'type' => 'flat',
        'csvDelimiter' => '',
        'records' => array($project),
        'fields' => array('project_id'),
        'rawOrLabel' => 'raw',
        'rawOrLabelHeaders' => 'raw',
        'exportCheckboxLabel' => 'false',
        'exportSurveyFields' => 'false',
        'exportDataAccessGroups' => 'false',
        'returnFormat' => 'json'
    );

    $ch = curl_init();
    curl_setopt($ch, CURLOPT_URL, 'https://my-api-server:4444/api/');
    $token = "<a users token from the database for access, identifies the project>";
    $data = array(
        'token' => $token,
        'content' => 'record',
        'format' => 'json',
        'type' => 'flat',
        'csvDelimiter' => '',
        //'fields' => array('study_instance_uid','transfer_project_name','transfer_mapped_uid','),
        'forms' => array('transfers'),
        'rawOrLabel' => 'raw',
        'rawOrLabelHeaders' => 'raw',
        'exportCheckboxLabel' => 'false',
        'exportSurveyFields' => 'false',
        'exportDataAccessGroups' => 'false',
        'returnFormat' => 'json',
        'filterLogic' => '[transfer_mapped_uid]="'.$StudyInstanceUIDInPACS.'"'
    );
```

Return information about the project (name, description, PI, REK-number, start/end dates).

```
       $data = array(
          'token' => $token,
          'content' => 'metadata',
          'format' => 'json',
          'returnFormat' => 'json'
       );
       $ch = curl_init();
       curl_setopt($ch, CURLOPT_URL, 'https://' . $REDCAPHOSTNAME . ':4444/api/');
```

```
  $data = array(
    'token' => $erg['project_token'],
    'content' => 'event',
    'format' => 'json',
    'returnFormat' => 'json'
  );
  $ch = curl_init();
  curl_setopt($ch, CURLOPT_URL, 'https://' . $REDCAPHOSTNAME . ':4444/api/');
```

```
  $data = array(
     'token' => $token,
     'content' => 'generateNextRecordName'
  );
  $ch = curl_init();
  curl_setopt($ch, CURLOPT_URL, 'https://' . $REDCAPHOSTNAME . ':4444/api/');
```


```
    var data = {
        'token': tokens[site],
        'content': 'formEventMapping',
        'format': 'json',
        'returnFormat': 'json'
    };

    var headers = {
        'User-Agent': 'Super Agent/0.0.1',
        'Content-Type': 'application/x-www-form-urlencoded'
    }

    // The penaly to calling request is that we have to wait here for .5 second
    // This wait will ensure that we don't flood redcap and bring it down using the API.
    var waitTill = new Date(new Date().getTime() + 10 * 1000);
    while (waitTill > new Date()) { }
    // a while wait ends

    var url = "https://abcd-rc.ucsd.edu/redcap/api/";
```

```
  $data = array(
    'token' => $token,
    'content' => 'exportFieldNames',
    'format' => 'json',
    'returnFormat' => 'json'
  );
  $ch = curl_init();
  curl_setopt($ch, CURLOPT_URL, 'https://fiona.ihelse.net:4444/api/');
```

Example access to end points (cURL).

### Export Project Info

```
#!/bin/sh
DATA="token=849725F85DCB10342FED8C9AC3BF6BD6&content=project&format=json&returnFormat=json"
CURL=`which curl`
$CURL -H "Content-Type: application/x-www-form-urlencoded" \
      -H "Accept: application/json" \
      -X POST \
      -d $DATA \
      https://redcap.helse-vest.no/api/
```

generated output:

```
{"project_id":14,"project_title":"DataTransferProjects","creation_time":"2019-04-11 10:00:33","production_time":"","in_production":0,"project_language":"English","purpose":4,"purpose_other":"","project_notes":"","custom_record_label":"","secondary_unique_field":"","is_longitudinal":1,"has_repeating_instruments_or_events":1,"surveys_enabled":0,"scheduling_enabled":0,"record_autonumbering_enabled":0,"randomization_enabled":0,"ddp_enabled":0,"project_irb_number":"","project_grant_number":"","project_pi_firstname":"","project_pi_lastname":"","project_pi_email":"","display_today_now_button":1,"missing_data_codes":"","external_modules":"","bypass_branching_erase_field_prompt":0}
```

### Export Events

```
#!/bin/sh
DATA="token=921AD1F8B4ADA41EA7A05696888CC83D&content=event&format=json&returnFormat=json"
CURL=`which curl`
$CURL -H "Content-Type: application/x-www-form-urlencoded" \
      -H "Accept: application/json" \
      -X POST \
      -d $DATA \
      https://fiona.ihelse.net:4444/api/
```

generated response:

```
[{"event_name":"Event 1","arm_num":1,"unique_event_name":"event_1_arm_1","custom_event_label":null,"event_id":41},{"event_name":"baseline","arm_num":1,"unique_event_name":"baseline_arm_1","custom_event_label":null,"event_id":966},{"event_name":"M5Y1","arm_num":1,"unique_event_name":"m5y1_arm_1","custom_event_label":null,"event_id":967},{"event_name":"M12Y1","arm_num":1,"unique_event_name":"m12y1_arm_1","custom_event_label":null,"event_id":968},{"event_name":"Y2","arm_num":1,"unique_event_name":"y2_arm_1","custom_event_label":null,"event_id":969},{"event_name":"Y5","arm_num":1,"unique_event_name":"y5_arm_1","custom_event_label":null,"event_id":970},{"event_name":"Y10","arm_num":1,"unique_event_name":"y10_arm_1","custom_event_label":null,"event_id":971},{"event_name":"Y15","arm_num":1,"unique_event_name":"y15_arm_1","custom_event_label":null,"event_id":972}]
```

### Export Records

```
#!/bin/sh
DATA="token=921AD1F8B4ADA41EA7A05696888CC83D&content=record&action=export&format=json&type=flat&csvDelimiter=&rawOrLabel=raw&rawOrLabelHeaders=raw&exportCheckboxLabel=false&exportSurveyFields=false&exportDataAccessGroups=false&returnFormat=json"
CURL=`which curl`
$CURL -H "Content-Type: application/x-www-form-urlencoded" \
      -H "Accept: application/json" \
      -X POST \
      -d $DATA \
      https://fiona.ihelse.net:4444/api/
```

generated response:

```
[{"record_id":"8DISC","redcap_event_name":"event_1_arm_1","redcap_repeat_instrument":"","redcap_repeat_instance":"","leave_alone_notes":"","leave_alone_current_rek":"","leave_alone_mrn":"","leave_alone_do_not_touch_complete":"","project_name":"8DISC","project_type":"","project_organization":"","project_contact":"Ole Bull","project_contact_email":"ole.bull@gmail.com","project_patient_naming":"8DISC[0-9][0-9][0-9]","project_rec_number":"","project_rec_start_date":"","project_rec_end_date":"","project_end_type":"","project_token":"98F6A90C61CB397C49BE2F8F6FB2B222","project_id":"33","project_active":"1","project_annotation_type":"","project_pat_import_folder":"","project_import_rule_1_tag":"","project_import_rule_1_regexp":"","project_use_autoid":"","project_autoid_aetitle":"","project_tsd_group":"","project_tsd_id":"","project_tsd_user":"","project_tsd_folder_name":"","project_features___0":"0","project_features___1":"0","project_features___2":"0","project_features___3":"0","project_end_request":"","project_end_request_who":"","project_end_data":"","project_end_table":"","project_end_dictionary":"","project_end_data_forwarded":"","project_end_confirm":"","project_end_ok":"","project_end_delete_sign":"","projects_complete":"0","rewrite_ex_tag":"","rewrite_ex_reg":"","rewritepixelexclusions_complete":"","tech_sender_role":"","tech_role_other":"","tech_pass_policy":"","tech_pass_helpdesk":"","tech_transfer":"","tech_save_rest":"","tech_logging":"","tech_who_has_access":"","tech_deliver_results":"","tech_backup":"","tech_end_project":"","tech_secondary_use":"","tech_sub_contractors":"","tech_name":"","tech_date":"","tech_sign":"","technical_capabilities_questions_complete":"0"}]
```

another example (adding records, forms and events):

```
#!/bin/sh
DATA="token=921AD1F8B4ADA41EA7A05696888CC83D&content=record&action=export&format=json&type=flat&csvDelimiter=&records[0]=1462-0004&records[1]=1490-0004&fields[0]=leave_alone_notes&fields[1]=leave_alone_current_rek&fields[2]=leave_alone_mrn&fields[3]=leave_alone_do_not_touch_complete&forms[0]=leave_alone_do_not_touch&forms[1]=projects&forms[2]=rewritepixelexclusions&events[0]=event_1_arm_1&events[1]=baseline_arm_1&events[2]=m5y1_arm_1&rawOrLabel=raw&rawOrLabelHeaders=raw&exportCheckboxLabel=false&exportSurveyFields=false&exportDataAccessGroups=false&returnFormat=json"
CURL=`which curl`
$CURL -H "Content-Type: application/x-www-form-urlencoded" \
      -H "Accept: application/json" \
      -X POST \
      -d $DATA \
      https://fiona.ihelse.net:4444/api/
```

# Research information system

A web-based application that uses the above API to store data. The web-application allows users to login (authorization and authentication using OAuth2.0). Admin users can create (enable) new (normal) user accounts, create projects and assign users to projects given a role. All access to data in the backend should be logged (change, create, delete table and a separate view table).
The web application is implemented in PHP. The PHP layer handles page rendering, sessions, and the OAuth2/LDAP login flow; all data access to the backend goes exclusively through the API.

# User interface to administer the backend

The user interface should exclusively use the API to create projects, edit the setup of a project and to store values into fields for projects.

Provide an admin interface that allows authenticated and authorized users to create new projects, setup a project (add arms, events, and instruments). Allow the user to reorder the list of instruments. Make the field record of the first instrument automatically the record_id field for this project. Provide a "designer" web application that allows to select an instrument and to edit, add and change its fields and the order of fields. Add a page to edit the instrument by event mapping (table with checkboxes) for each arm. Assume there is only a single arm to start with.

# User interface to add data

Users login and see a list of projects they have access to.

User selects a project and the project screen shows a summary of the project (number of records, instruments, fields).

The project screen allows the user to "Setup" (permission "project_admin", add/remove arms, instruments, events, mappings between them), "Design" (create a new instrument, edit fields in an existing instrument), "Record status dashboard" (show table of records and instrument by events) and "Export" (export data for a project based on the users permissions for export).

Create a projects "record status dashboard" that lists all record_ids in a project with their instruments sorted by event and ordered based on the order of instruments in each arm. Each instrument should be rendered with a small graphic that indicates if any of the fields in that instrument have a value or if none of the fields have a value (gray circle).

# Projects

A project should only be visible to a user if they are in the administrator group, or if they are a member of the project. All members of a project that are not assigned to a project role should have full permissions. The interface should only present objects to sub-pages if the role/permission of the user allows them to use it.

# Export formats

Support two export formats. a) "Export as csv (raw)" and b) "Export as csv (labels)". For the raw format multiple-choice fields should export with their numeric values. For export type "labels" instead save the text of the field choice. 

To save a multi-valued field such as a checkbox type field (multiple answers) save one column for each choice. Use the fields name (lower-case with underscores and warning if over 26 characters) followed by three underscores and the numeric value (the three-underscore notation, see "Corrections for interface"). Here an example. A checkbox field called "demo_habits" with two choices coding 

```
1, smoking
2, drinking
```

would be written in the csv exported file as one column "demo_habits___1" and a second column "demo_habits___2" for the two choices (1/0 coding, export type "raw"; export type "labels" writes the choice text when checked and nothing otherwise).

# User interface details

Use the latest bootstrap templates (v5.x). After logging in the main website should have functionality in a sidebar window. Selecting different functions (like setup) should load the corresponding page in the right hand panel.

The use flow should start with a) login, b) present a list of the projects the user has access to and c) opening a projects home page.
On the projects home page the user can select options to i) setup the project, ii) to design all instruments, iii) to create arms and events, to iv) assign instruments to arms and events and to v) administer users in the project (match roles to permissions) and to iv) export.
After finalizing the setup of the project the "Record Status Dashboard" should be used to a) list all participants and to b) create a new participant. Creating a new participant (enter record_id string) that participants overview page should be shown, listing all arms, instruments and events with a color-code (no data, some data, finished data entry). Such color codes (dropdown) should be assigned by the user at the end of each data collection instrument (not for surveys).
Selecting an instrument on the participant page should open the list of fields for that participant (existing values filled into all fields). Based on the users permission values can be changed in this view.

As arms will be used rarely all arm dependent section can be hidden using a tab-interface. The information of the first arm (arm_1) should be displayed by default - for example the instrument-event mapping as instruments as rows and events as columns (table entries as checkboxes). An instrument can be assigned to none, one or several events. Adding a new event (allow changing of event order) should allow the user to assign more instruments to the new event.


# Details

## Questions: 
"ASM-API-3 (normative) + the audit design both say UI data entry submits as content=record&action=import against the data API, 'initiated by the PHP layer with the user's project token.'
But the session is specified to store identity only — Authentication_Authorization_Design.md:120: 'project tokens live in user_projects.token, never in the session' — and no admin-API endpoint returns a member's project token (only the one-time add/rotation response does)."
Answer: Allow the admin-API endpoint to return a member's project token.

Support different time zones for the internal storage of dates and times. Support projects that collect data in different time zones using the browser timezone information.

Some "projects" table information is better stored in an instrument of a project "DataTransferProjects". Simplify the table projects and remove information such as the options (pathology, radiology, etc.), end_provision and event names. Keep information about the PI and the field for REK number. Keep also a field for the main supporting institution.

Authentication ("users" table) should also support a table-based authentication options. If first installed and not linked to either LDAP or oauth a table-based admin account should allow the user to setup the research electronic data capture systems authentication and authorization in the user interface.

To identify a user from oauth and LDAP use their institutional email address.

User accounts should have a limited time (days) they are valid. That time can be "0", which is indefinite.

User accounts that do not have a login in the last N days (180) should be "disabled". An admin user needs to "enable" them again before the user can gain access to the system again. Display such information for the admin user on the user overview screen (used to assign users to projects, etc.).

Add a by-user configurable two-factor authentication. It should cover a phone-based key option and an email option.

The generateNextRecordName is only for projects with the property "auto-generate-record-names". Such a project uses integers (start with 1) as record_ids. The second options for projects is to be "user-defined-record-names". Such names are strings like "<project acronym>_<numeric site code>_<numeric value with leading zeros>".

For authentication with LDAP use ext-ldap native php and for OAuth workflows use a library such as jumbojett/OpenID-Connect-PHP.

For project documentation purposes create a user view that shows the data dictionary of the project (list of instruments and their fields) as a table. Add a feature to export the data dictionary similar to the assets/Example_data_dictionary csv file.

Project name: CLARA - "Clinical Logbook for Automated Research Assistance", Related to a light-towers log-book

## Some more details

Create some administration instructions as human readable markdown files covering initial setup and testing.

## Upgradability and versioning

Upgrades: Support either a full installation or, a rolling versioned update installation. The update installation should adjust existing tables without loosing collected data (projects, instruments, fields, arms, roles, etc.). To update an installation from a compatible version to the current update installation a folder copied to the installation directory should be sufficient. Use the folders name (like clara_v1.0.0) to indicate the update installation version number. The user interface should allow admin users to start a versioned update installation process. If the process is successful (bump the version number in the database tables).

## Project modes

Every project is in exactly one of three modes: development, production, or analysis. Only an installation admin user (`is_admin`) can change the mode — a project's own project admin cannot (owner decision 2026-09-27). Staging is run by the project admin as before.

### Development
- Default mode for new projects.
- Setup and data entry work as usual; all functionality available.

### Production
- Setup changes are staged and activated as a group:
  - Start staging — begins a staging set (e.g., add or modify instruments). While staged, ongoing data collection continues to use the currently active instrument versions.
  - Commit staged changes — activates the whole staging set at once.
- Breaking-change warning: before committing, warn about changes that would make existing project data inconsistent:
  - No warning (non-breaking): adding a field, changing a field description, adding options to an existing dropdown.
  - Warning (breaking): any change that makes recorded data inaccessible, e.g., deleting a field.

### Analysis
Data entry is disabled; viewing and exporting remain available according to each user's permissions. Admin users can still interact with the project.

- Setup changes are allowed for admin users and apply immediately — no staging set. A change that classifies as breaking warns first and applies only on the admin's confirmation, using the production classification (owner decision 2026-09-27).

### Transitions

| From → To	| Who |	Prompt / effect |
|-------|--------|--------|
| development → production	| installation admin	| Ask whether previously stored data should be kept or deleted |
| production → development	| installation admin	| Keep all data |
| production ↔ analysis	| installation admin	|  Keep all data |
| analysis → development	| installation admin	| Keep all data — the way out of analysis without passing through production again (owner decision 2026-09-27) |

A project enters analysis only from production, where the data entry it disables has actually happened; development → analysis is not offered. No mode change of any kind is possible while a staging set is open — commit or discard it first (owner decision 2026-09-27).

## Field validation

Field validation should be extensible by adding additional validations (regular expressions with a given name) to the database. Use the existing email and MRN entries, add an international phone number validation type such as "+47 55566777" as well as a national phone number type "55566777".

## Rate limitter

Using the API from the web-application or from external scripts should be rate-limitted based on the incoming IP address. Allow up to 600 calls per minute from a single IP source. Check if our setup allows for unique IP addresses from incoming calls. Make rate-limitting threshold values customizable in the administration interface.
If an IP hits the currently active rate limit all requests from that IP should be ignored for (configurable) 10min. After this period requests from that IP should be handeled again (restart rate limit check).

## Authentication order

- before a user logs in, they should be able to select an authentication source by name (resolves internally to table-based, or an LDAP(s) source or an OAuth provider)
- a name presented to the user for an authentication source should be similar to "Hospital 1", "Hospital 2", etc.
- allow for more than one authentication source to have the same name
- allow for multiple names per authentication source
- for login try each authentication source with the same name in parallel - first "login ok" response wins

## Instrument level completion info

The 3-state record completion (binary today, REQ-API-074) is by instrument only (fix REQ-API-074). The user interface should allow a user to set the instrument completion code as a new (always displayed last in the instrument) field in the "record instrument" web view. If the instrument is marked as a survey this completion info is filled in automatically (complete, green).

## Record history by field

The "record instrument" web view shows all fields for an instrument with values by record, arm, repeating instrument. The web views shows after clicking an instrument button/icon in the "record status dashboard". In the record instrument web view next to each fields description (only editable in designer) and value (editable in record instrument) a small "history" button should allow the user to see a table with previous values (record-history with dates value was entered and the user account). See also `API_Endpoints_Design.md` §4.16.

## Arms, events and instruments

In all projects there should always be at least one arm ("arm_1"), event ("baseline") and instrument ("instrument"). Adding, deleting and re-ordering of arms, events, and instruments should be possible. Re-ordering should not change the arm, instrument, or events {id}. If the user deletes the last instrument, only the fields in that instrument should be deleted. The instrument should be renamed to "instrument". It should not be possible to delete the last remaining arm or event but a) the arm is renamed to "arm_1" and the event is renamed to "baseline" and b) the events offset days are reset to 0 +-0.

Instrument names may contain ASCII letters, digits, spaces and underscores, up to 255 characters.

A new project should display only two fields in its first "instrument". The record_id field (always first field in first instrument) and the complete (instrument level) dropdown field, which is always the last field. Deleting the last remaining instrument should result in the same setup.

## Web interface generals

The assets/table_based_authentication... is an example for a partial admin screeen (user accounts) only. Other pages/partial screens/applications are expected to have their relevant code in their own js/all.js.

Later: Build a new AC.php for web/ fixing issues and extending it to support table-based, LDAP(s) and OAuth flows.

## Translations workflow

In the translation workflow the admin users request (export) from the admin web interface a table with user interface translations (csv, 1 column for english and 1 column for the target translation language). They upload a filled in table (csv) with all or some of the target language translations. The upload should trigger LANGUAGE_CACHE to invalidate. A user can select his standard language on first login (store as part of the user info) or change the standard language later on the users profile page (list users email as well).

## Technical debt

Keep a list of technical debt. Include things like node, nvm, composer, php and all imported external libraries. Include expected range of version numbers (if known) the solution is likely to work with (like would php7 still work or are we using features that only exist in php8?). The overview should be sufficient to evaluate the technical debt of Clara separated into development environment (building Clara), api/ and web/. Add this list to the existing documentation (maybe in docs/index.md?).


## Later: alternative admin WebLLM interface

For admin users add a webllm based interface that can access the api (read only mode, or read and write) through an mcp server. The webllm application should preload a model for tool use and stream responses to the user (see for example https://github.com/OpenLinkSoftware/WebLLM-Tools-Sample). Use cases are:
- request information about projects
- add new records to a project using a list of record_ids or a spreadsheet with additional fields
- suggest a design for a longitudinal study (Setup), ask for good event names, assign instruments, make them surveys if needed and make them repeatable
- statistics about stored data in a project (marginal statistics, t-tests and linear mixed effects models)
- answer questions about data stored in different projects - like distribution of "sex at birth" variables by project
For info graphics use ggplot2 or matplotlib.

Add some examples using a "/help" command that lists successful prompts.

Add a command that lists the current metric values as "/metrics".

Show the current context length and the maximum length setup for the current model.

## Better documentation

For Requirements/, Plan/, and Design/ documents provide a classification of relevance for all codes into: "security", "performance", "workflow", "scalability", "resilience". Keep that information as a grouped summary table (Requirements/*.md, relevance, code list) as part of docs/index.md.

## Performance metrics as part of api

The api should measure performance metrics like response times and memory amounts for database operations and api internal data processing. The information should be sufficient to later evaluate extensions to the infrastructure that runs the api and to the database system that the api talks to.

Use d3.js to plot the metric values from api/v1/system/metrics over time on a new control panel page Monitoring. Show the current values at a 1 second interval and show a d3.js line graph for the last 10 minutes; that span is configuration (`MONITORING_PERIOD_MINUTES`, 1–1440 minutes, REQ-CFG-034), so `60` gives back the hour this line asked for until the owner decision of 2026-10-21 (`System_Configuration_Requirements.md` DEV-CFG-7). Add to this page a table with the currently blocked IP addresses due to the rate limiter. Update this table as well every second.

Add a Stress Test button to Monitoring. An administrator can start a background run that creates `StressTest01` through `StressTest40`, adds instruments and sample data with every record filled completely — every instrument of the project present, every checkbox box checked — and reports progress on the page. The run should take about twenty minutes on the development machine (owner decision of 2026-10-27: forty projects filled completely, up from the five sparse ones of 2026-10-23). Starting it again reuses the projects that are already there: an existing target keeps its events, instruments and fields and only receives new records, numbered above the highest record identifier those projects hold, so successive runs grow one dataset instead of refusing to start; a target that exists without its instruments is completed (owner decision of 2026-10-25, superseding the refusal on existing names of 2026-10-23). Leave the projects and data in place when the run finishes; the administrator removes them manually to reset the test. Disable the stress test while rate limiting is enabled on this CLARA (owner decision of 2026-12-01).

Add the metrics as part of the stress test. Collect during each phase the mean and standard deviation for the metrics and add them to the stress test report.

## Date fields in the record view

To make it easier to enter dates add a date selector (same as used on the REK start date field in Projects). Also add a "now" button that fills in the current date (button inline with the date field).


## Add an is_admin "system administrator" flag to user

The bootstrap user with "is_admin" should be used during setup of the system only. The bootstrap user should at any point be able to make another user account "is_admin" with all system permissions ("system administrator"). An api endpoint should allow is_admin users to assign "is_admin" to other existing users (is admin group). The administration user interface should display current system administrators add/remove this permission. At least one is_admin user should always exist (including the bootstrapped account).
Prevent all is_admin users from loosing access. 


## Error messages by api

If the API cannot fulfil the request of the user to import data it should generate an error message like the following:

```
{"error":"The following values of redcap_event_name are invalid: v1_arm_1_arm_1"}
```

Data producing the error: 

```
[
    {"record_id": "TNT-RECORD-17-025", "redcap_event_name": "v1_arm_1_arm_1", "first_name": "TNT-RECORD-17-025", "last_name": "TNT-RECORD-17-025"}, 
    {"record_id": "TNT-RECORD-17-019", "redcap_event_name": "v1_arm_1_arm_1", "first_name": "TNT-RECORD-17-019", "last_name": "TNT-RECORD-17-019"}, 
    {"record_id": "TNT-RECORD-17-020", "redcap_event_name": "v1_arm_1_arm_1", "first_name": "TNT-RECORD-17-020", "last_name": "TNT-RECORD-17-020"}, 
    {"record_id": "TNT-RECORD-17-021", "redcap_event_name": "v1_arm_1_arm_1", "first_name": "TNT-RECORD-17-021", "last_name": "TNT-RECORD-17-021"}, 
    {"record_id": "TNT-RECORD-17-022", "redcap_event_name": "v1_arm_1_arm_1", "first_name": "TNT-RECORD-17-022", "last_name": "TNT-RECORD-17-022"}, 
    {"record_id": "TNT-RECORD-17-023", "redcap_event_name": "v1_arm_1_arm_1", "first_name": "TNT-RECORD-17-023", "last_name": "TNT-RECORD-17-023"}, 
    {"record_id": "TNT-RECORD-17-024", "redcap_event_name": "v1_arm_1_arm_1", "first_name": "TNT-RECORD-17-024", "last_name": "TNT-RECORD-17-024"}, 
    {"record_id": "TNT-RECORD-17-026", "redcap_event_name": "v1_arm_1_arm_1", "first_name": "TNT-RECORD-17-026", "last_name": "TNT-RECORD-17-026"}
]
```


# Security relevant findings

Fixed findings carry a **Status** line with the date and how the fix landed; the original finding text is kept unchanged as the record of what was wrong.

### F1 — Local-password brute force bypasses lockout and audit (High)

- **Where:** `web/app/Auth.php:95`, `api/internal/admin/auth.go:196`.
- **What:** The web login calls `POST /api/v1/auth/verify-password` first and calls `login` only on success. `verifyPassword` neither checks `h.lockouts.locked` nor records a failure, and writes no audit entry. Its comment says the brute-force check runs in PHP, but PHP has none. `tests/php/router_test.php:241` codifies the behaviour.
- **Impact:** Unlimited online guessing of any local account, including the bootstrap admin. No `login_failure` audit trail. The IP rate limiter is off by default (`rate_limit_enabled` opt-in).
- **Fix:** In `verifyPassword`, reject when the address is locked and call `h.lockouts.failure` on a bad password. Alternatively, have PHP finalize every failed race with a `login` call carrying `attempts`, as the design describes. Turn the IP rate limiter on by default for `/api/v1/auth/*`. Add a regression test.
- **Status:** Fixed 2026-10-02 (server-side option). `verifyPassword` rejects a locked address with `429 rate_limited`, counts every bad password toward the Sequence E window, and writes a `login_failure` audit entry; the IP rate limiter stays on for `/api/v1/auth/*` even when `rate_limit_enabled` is off. Regression tests `TestVerifyPasswordLockoutAndAudit` and `TestRateLimitAlwaysOnForAuthPaths`; `Design/Authentication_Authorization_Design.md` §2.3/§2.6/§2.9 updated to match.

### F2 — Audit endpoint leaks live tokens and PHI to any member (High, Req-change)

- **Where:** `api/internal/admin/queries.go:271` (`listAudit`), `auditViewEntry.Token`; REQ-API-078, REQ-AUD-018.
- **What:** A non-admin only needs membership of the project. A member with `no_access` can call `GET /api/v1/audit?type=views&project=N` and receive the plaintext data-API token of every member who exported records. `type=events` returns `details` with old/new values of every changed record, ignoring the caller's arm levels and DAG.
- **Impact:** Privilege escalation, because a stolen token carries its owner's export and delete rights. It also discloses PHI the caller is not allowed to see.
- **Fix:** Restrict audit reads to `is_admin` or `project_admin`. Store a token fingerprint (for example the first 8 hex digits of SHA-256) instead of the token. Filter or redact `details` by the caller's arm and DAG visibility.
- **Status:** Fixed 2026-10-02 via the access-restriction option, tightened to `is_admin` only (`project_admin` also rejected). `listAudit` now runs through `requireAdmin`; REQ-API-078, ASM-API-2, REQ-AUD-019 and the Design documents (API_Endpoints §4.15, Audit_Logging §7, User_Interface route table) updated to match; regression in `TestListAudit` (member and outsider both get 403). The token-fingerprint and `details`-redaction sub-fixes were not implemented — with reads reserved to `is_admin`, they remain defense-in-depth against an administrator's own view only.

### F3 — Survey link writes any field of its record (High)

- **Where:** `api/internal/dataapi/record_import.go:205`.
- **What:** The link check pins `record_id` and `form_name`. However, the field loop accepts every dictionary field present in the row, not only fields of `form_name`.
- **Impact:** An anonymous respondent can overwrite clinician-entered data, identifiers or other instruments of their record. The overwrite is audited but not prevented.
- **Fix:** Reject or ignore fields whose `Instrument != formName`, except the record identifier. Apply the same rule to project tokens, so `form_name` means what it says.
- **Status:** Fixed 2026-10-02. The import field loop rejects any field whose instrument is not the request's `form_name` (the record identifier stays exempt), for survey links and project tokens alike — a row can now only write its own instrument. Regression tests `TestRecordImportRejectsForeignInstrumentFields` and `TestSurveyLinkCannotWriteForeignInstrumentFields`.

### F4 — DAG bypass on import (High)

- **Where:** `api/internal/dataapi/record_import.go:260`.
- **What:** Export and delete restrict to the caller's active group. Import loads the existing record and writes to it without comparing `entity.DagGroupID` to the caller's group.
- **Impact:** A site-A user can overwrite site-B records. The `added`/`updated` result also confirms that a record ID exists in another group.
- **Fix:** When the caller has an active group and the entity exists with a different group, return the same row-level failure as a validation error. Extend `TestRecordDAGScope` to cover import.
- **Status:** Fixed 2026-10-02. Import compares the caller's active DAG to `entity.DagGroupID`; an existing record in another group (or in no group) fails the row with `PERMISSION_DENIED`, matching export and delete visibility, while new records still join the caller's group (REQ-API-093). `TestRecordDAGScope` now covers import.

### F5 — Unbounded recursion in the expression parser (High)

- **Where:** `api/internal/validate/expr.go:532` and `:893` (recursive descent), called from `record_export.go:219`.
- **What:** Each `(` recurses through four functions with no depth limit. The data-API body may be 32 MiB. A Go stack overflow is a fatal runtime error that `recover` cannot catch, so the whole process exits.
- **Impact:** Any token holder with an export level can repeatedly crash the API for all users. Admin-entered branching and calculation expressions share the parser.
- **Fix:** Cap expression length (for example 4 KiB) and nesting depth (for example 64) in `tokenize` and the parsers. Parse `filterLogic` once per request instead of once per record.
- **Status:** Fixed 2026-10-02. `tokenize` rejects expressions longer than 4 KiB; a shared nesting guard caps parentheses, groups and unary operators at 64 levels across all three parsers (calculation, branching, logic). Export compiles `filterLogic` once per request via the new `validate.CompileLogic`. Regression tests `TestExpressionDepthLimit`, `TestExpressionLengthLimit`, `TestCompileLogic`.

### F6 — `filterLogic` re-identification in de-identified exports (Medium, Req-change)

- **Where:** `api/internal/dataapi/record_export.go:219`.
- **What:** Identifier and free-text columns are dropped below `export_full`. The filter, however, evaluates against all stored values.
- **Impact:** A `export_de_identified` user can probe with `[name] = 'Jane Doe'` or `[dob] = '1980-01-01'` and learn which record belongs to whom. This defeats GD-2's de-identification promise.
- **Fix:** Reject filters that reference fields outside the column set permitted at the applied export level.
- **Status:** Fixed 2026-10-17. The export compiles `filterLogic` once per request and then refuses any reference to a value the response does not deliver **verbatim**, before it reads a record: a pair at `export_none` or unmapped at the referenced event, a direct identifier below `export_full`, unapproved free text at `export_de_identified`, and — beyond this finding's original wording, because it is the same oracle — a personal field the file hashes and a date it shifts. Two cases stay readable: a field that carries no values at all (`description`, `header`, `transfer`, a checkbox's own row), which discloses nothing, and any value the caller may export but did not request — the bound is the level, never the `fields[]`/`forms[]` selection, so REDCap callers and the recorded Fiona calls keep working. The record identifier belongs to no pair and reads where its column appears (GD-8). A refusal answers 400 with the body an unparseable expression answers — one answer for every reason, so the refusal enumerates nothing (REQ-API-039) — and writes nothing to either audit table (REQ-AUD-004); both export surfaces behave alike. Carried by new requirement **REQ-EXP-054**, with REQ-API-025 and REQ-EXP-004 amended; `API_Endpoints_Design.md` §3.2/§3.6.3, `Data_Export_Anonymization_Design.md` §4.4/§6/D-8, both Plan documents and the two `openapi.json` descriptions updated to match — including the per-pair sentence of `Data_Export_Anonymization_Design.md` §6 that has demanded this since 2026-10-04 without any code or REQ ID behind it. Regression tests `TestRecordExportFilterSensitivityGate` (every refusal reason, the uniform body against the malformed expression's, permitted filtering at de-identified and full strength, and `[age]` readable at one event and refused at another) and `TestLogicProgramRefs`. What remains is not a leak: a caller may still ask through a filter about any value it may export as stored.

### F7 — Plaintext data-API tokens at rest (Medium, Req-change)

- **Where:** `user_projects.token` (`api/internal/db/repo_identity.go:353`), `audit_events.token`, `audit_record_views.token`.
- **What:** Tokens are random (122 bits) but stored and logged verbatim. REQ-API-102 requires re-fetching the token, which forces plaintext storage.
- **Impact:** Read access to the database, a backup, or the audit tables yields working API credentials for every member.
- **Fix:** Store `SHA-256(token)` and look it up by hash. Show the token once at issue or rotation, and drop the re-fetch endpoint. For PHP's own UI data entry, use the admin API with `X-Internal-User-Id` rather than a member token. Audit a fingerprint only.

### F8 — Service token as master key; shared listener (Medium)

- **Where:** `api/internal/httpapi/httpapi.go:34-37`, `admin/auth.go:97-117`, `config/config.go:235`.
- **What:**
  - Whoever holds `INTERNAL_SERVICE_TOKEN` can act as any user through `X-Internal-User-Id`.
  - With the token, `source: oauth2` logs in as any existing user with no credential and no 2FA.
  - `/api/v1/` is served on the same listener as the public `/api/`. Isolation depends entirely on an nginx config that is not in the repo.
  - There is no minimum token length.
  - `APP_ENV` defaults to `development`, where `dev-internal-token` is accepted.
- **Impact:** One proxy misconfiguration, or a forgotten `APP_ENV=production`, exposes the full admin API to the internet with a publicly known token.
- **Fix:**
  - Serve the admin API on a separate listener (a Unix socket or a loopback-only port).
  - Require at least 32 random bytes for the token, and default `APP_ENV` to production.
  - Ship and test a reference nginx config that strips the `X-Internal-*` headers.
  - Consider a short-lived signed assertion from PHP (HMAC over user ID, timestamp and method/path) instead of a static bearer.

**Status:** Partially fixed. The reference configs landed 2026-10-18: `deploy/nginx/clara.conf` and `deploy/apache2/clara.conf` strip `X-Internal-*` and refuse to route `/api/v1`, INSTALL.md §11 states the same rules, and `e2e/tests/deployment.spec.ts` checks all three agree — so isolation no longer depends on a config that is not in the repository. Minimum length fixed 2026-10-19: outside development both components refuse an `INTERNAL_SERVICE_TOKEN` shorter than 32 bytes (`config/config.go`, `web/app/Config.php` per REQ-CFG-004), `.env.example` says so, and each side has a test naming the boundary. Still open: holding the token still means acting as any user, with no peer-address check at the boundary — a loopback/`TRUSTED_PROXY_CIDRS` guard is the small version of that fix and a signed short-lived assertion the large one, which was considered and not adopted (DEV-AUTH-17); `source: oauth2` still authenticates without a credential and skips the second factor; administration and public data still share one listener; `APP_ENV` still defaults to `development`.

### F9 — Spoofable client IP (Medium)

- **Where:** `web/app/Request.php:139`.
- **What:** `clientIp()` returns the browser's `X-Real-IP` header when present, and forwards it to the API. The API trusts it because PHP is a trusted proxy. Safety depends on nginx overwriting `HTTP_X_REAL_IP` with a `fastcgi_param`.
- **Impact:** Attackers rotate fake IPs per request to defeat the rate limiter, and forge the IP in `password_reset_requested` audit entries.
- **Fix:** In PHP, use `REMOTE_ADDR` unless it is inside a configured trusted-proxy list, mirroring `SourceIP` in Go.
- **Status:** Fixed 2026-10-16. `Request::clientIp()` applies the API's rule on its own direct peer (REQ-API-125 amended): `REMOTE_ADDR` is the caller, and only a peer inside `TRUSTED_PROXY_CIDRS` — the API's variable, now read by both components from the one `.env`, so nobody can be trusted in one component and not the other (`System_Configuration_Design.md` §3.9) — may replace it with the `X-Real-IP` that peer received. A header on its own can no longer move the address: an nginx that forgets `fastcgi_param HTTP_X_REAL_IP` now limits and audits by the connection address rather than believing the browser, and a forwarded value that names no address is dropped instead of crossing the internal boundary. PHP parses the list once at startup into `Clara\TrustedProxies` (CIDR or bare address, malformed entry refuses startup), and the Configuration Check states which chain is in effect — including an unlisted proxy whose forwarded address is being discarded (§5.10, check `web.client_ip`). Regression tests: `tests/php/client_ip_test.php` (spoofed header ignored, listed proxy honoured, unlisted peer, missing `REMOTE_ADDR`, front-controller wiring) and the caller-address cases in `ConfigCheck rating`.

### F10 — Bootstrap admin auto-promotion via external IdPs (Medium, Req-change)

- **Where:** `api/internal/admin/auth.go:106`; REQ-AUTH-007, GD-4.
- **What:** Every OAuth2 or LDAP login whose email equals `ADMIN_BOOTSTRAP_EMAIL` creates or re-enables the account and sets `is_admin = 1`. That includes an account another admin deliberately disabled.
- **Impact:** Whoever controls that address at any configured IdP becomes an admin. Examples are a Google provider that accepts unverified or personal addresses, or an LDAP `mail` attribute a user can edit. Disabling the bootstrap admin also cannot stick.
- **Fix:**
  - Promote only on the local source, or only while no other admin exists.
  - Never re-enable a disabled account.
  - Require `email_verified = true` from OIDC providers.
- **Status:** Fixed 2026-10-24. Login-time promotion creates the row only when absent, never re-enables a disabled account, and promotes an existing enabled row only on a `local` login or while no other enabled administrator exists (`Store.EnsureBootstrapForLogin`; REQ-AUTH-007 revised, DEV-AUTH-15). Administration after setup is assigned through `PUT /api/v1/users/{id}` with `is_admin` (REQ-API-136), and at least one enabled administrator always exists (REQ-AUTH-068). Regression tests `TestAuthBootstrapDisabledStaysDisabled`, `TestAuthBootstrapNoRePromotion`, `TestUpdateUserAdminFlag`, `TestLastAdminRevocationRace`. OAuth login also now requires the selected email claim's `email_verified` claim to be the JSON boolean `true`; an absent, false, or mistyped value is rejected before the API login call (`web/app/Oauth.php`, REQ-AUTH-078). The API-side signed-assertion verification of REQ-AUTH-076…084 remains separate open work.

### F11 — Survey links do not expire (Medium, Req-change)

- **Where:** `api/internal/dataapi/auth.go:234`.
- **What:** Only `revoked` is checked. A link stays valid for re-submission indefinitely.
- **Impact:** A forwarded or leaked link lets anyone rewrite a completed response at any time.
- **Fix:** Add `expires_at` and an optional lock once the instrument is marked complete.
- **Status:** Fixed 2026-10-08 — without `expires_at`, and not through the completion lock this fix suggested: a survey instrument's `finished` state is automatic and takes no assignment (REQ-API-074), so there is nothing for anyone to mark complete. The link instead carries **one submission**: the save that stores the submitted row stamps `survey_links.collected_at` inside its own transaction, and a link bearing that stamp admits nothing further — 410 `Survey already submitted`, while an unknown or revoked token keeps the uniform 401 (REQ-API-145; REQ-AUTH-039/040 revised, `API_Endpoints_Design.md` §3.10). That stamp is a conditional write and doubles as the race guard, so two concurrent submissions store exactly once. Filling the survey again is a deliberate act: a member clears the instrument's values (**delete instrument values**, REQ-API-036) and issues a fresh link (`POST …/survey-link`, refused 409 while values remain — REQ-API-146). No expiry column was added, so the residual exposure this finding describes is narrowed rather than closed: a leaked link lives until it is used once, then never. Regression tests `TestSurveyLinkSecondSubmissionGone`, `TestSurveyLinkConcurrentSubmissionStoresOnce` (`api/internal/dataapi/surveylink_test.go`).

### F12 — No password policy (Medium, Req-change)

- **Where:** `api/internal/admin/passwords.go:106`, `changeMyPassword`, `bootstrapAdmin`.
- **What:** Any non-empty password is accepted. bcrypt rejects passwords over 72 bytes, which surfaces as a 500.
- **Fix:** Enforce a minimum length of 12 and a maximum of 72 bytes with a clear 400. Optionally check a local breached-password list. Apply the same rule to `ADMIN_BOOTSTRAP_PASSWORD` at startup.
- **Status:** Fixed 2026-10-02 (breached-password list not implemented). Minimum 12 characters / maximum 72 bytes with a clear 400, enforced on setup completion (after token validation), self-service change (after the current-password check), user create/update, and `ADMIN_BOOTSTRAP_PASSWORD` at startup — no policy-free path remains. Regression tests `TestPasswordPolicyOnSetupCompletion`, `TestPasswordPolicyOnSelfServiceChange`, `TestValidatePasswordPolicy`. **Amended 2026-10-11:** with the switch to argon2id (DEV-AUTH-16) the 72-byte maximum, which existed only for bcrypt, became 1,024 bytes — still a clear 400, now bounding the work one request can ask for.

### F13 — Account enumeration (Low)

`admin/auth.go:88` answers `account_not_found` for an unknown email and `bad_password` for a wrong password. It also skips bcrypt for unknown users, so response timing differs. Password-reset requests send mail synchronously only for real accounts. **Fix:** Return one code. Run a dummy bcrypt comparison for unknown users. Send reset mail asynchronously.

### F14 — Open redirect (Low)

`LoginController.php:90` accepts `next=/\evil.example`, which browsers normalize to `//evil.example`. **Fix:** Reject backslashes and control characters. Better, require `parse_url` to yield only a path. **Status:** Fixed 2026-10-19 — the rule lives in one place, `Response::isSameSitePath` (`web/app/Response.php`), used by the login landing page (`LoginController::safeNext`) and by every mutation's return-to (`Controller::redirectBack`), which held a second copy of the two-prefix check this finding names. A target is honoured only when it starts with a single slash and carries no backslash and no control character: that admits `/\host`, whose backslash a browser folds away before resolving, and tab- or NUL-padded `//host` as well, both of which the old two-prefix comparison accepted. Regression in `tests/php/router_test.php` (the four accepted forms, plus an accept/refuse matrix for the predicate; REQ-TECH-024). The `parse_url` form of the fix was not taken — it accepts `//host` unless a prefix rule is applied anyway, and a URL that fails to parse is a second failure mode rather than a tighter check.

### F15 — Unbounded limiter maps and targeted lockout (Low)

The `authLockout`, `addressLimiter` and `sendLimiter` maps (`lockout.go:35`, `passwords.go`, `tfa.go`) are never swept. Random email addresses grow memory without bound. Anyone can also lock out a known user, including the admin, for 15 minutes at a time. **Fix:** Sweep these maps as `RateLimiter` already does. Key the lockout on (email, IP) as well as email, or add a CAPTCHA-free backoff. **Status:** Partially fixed 2026-10-19 — the sweeps, not the re-keying. All three maps now prune themselves the way `dataapi.RateLimiter` does: at most once a minute, from inside whichever call notices, keeping an entry only while it holds a failure inside its window or a lockout that has not run out (`admin/lockout.go`, `addressLimiter` in `admin/passwords.go`, `sendLimiter` in `admin/tfa.go`) — no goroutine, no timer. Keys are capped at 254 bytes, the longest address RFC 5321 permits, which matters because `decodeBody` admits 8 MiB and these maps are consulted before any account lookup, so the strings stored are the ones a caller invents. Tests in `limiter_sweep_test.go`, including that a live lockout survives its own sweep. Two corrections to the finding as written: `sendLimiter` is keyed by account id, so invented addresses never grew it (its sweep only frees entries of deleted users), and the targeted lockout remains exactly as available as before — keying on (email, IP) or adding backoff contradicts REQ-AUTH-035's wording ("for that email … rejected for 15 minutes") and is a requirements change first. That change should carry a caveat: every PHP request arrives through one proxy hop, so an (email, IP) key degenerates to email-only unless `TRUSTED_PROXY_CIDRS` is configured, and an IP-only key would let an attacker rotate addresses to escape the lockout entirely.

### F16 — Missing server timeouts (Low)

`cmd/server/main.go:86` sets only `ReadHeaderTimeout`. Slow request bodies, up to the 32 MiB cap, can hold connections open indefinitely. **Fix:** Set `ReadTimeout`, `WriteTimeout` (generous for exports), `IdleTimeout` and `MaxHeaderBytes`. **Status:** Fixed 2026-10-02 — `ReadTimeout` 5 min (a full import on a slow uplink), `WriteTimeout` 10 min (large exports), `IdleTimeout` 2 min, `MaxHeaderBytes` 1 MiB.

### F17 — Session lifecycle (Low)

PHP sessions have an absolute lifetime only, with no idle timeout. A password change or reset does not end other sessions (DEV-AUTH-13). `SESSION_COOKIE_SECURE` defaults to `0`, and `SESSION_DIR` points at `/tmp`. **Fix:** Add an idle timeout of about 30 minutes. Store a per-user session epoch that the API bumps on password change. Refuse non-secure cookies when `APP_ENV=production`. Use a private 0700 session directory. **Status:** Fixed 2026-10-11 except the session directory (DEV-AUTH-17, `Authentication_Authorization_Design.md` §3.1). Idle timeout `SESSION_IDLE_TIMEOUT` (default 30 min) beside the absolute `SESSION_LIFETIME`; `users.session_epoch`, raised by every password write, every disable, an administrator's two-factor reset and a detected replay, checked as `X-Internal-Session-Epoch` (supersedes DEV-AUTH-13); production refuses `SESSION_COOKIE_SECURE=0`, and a `Secure` cookie is named `__Host-…`. Added beyond the finding: session id rotation every 15 minutes with replay detection (REQ-AUTH-072/073). Still open: `.env.example` keeps `SESSION_DIR=/tmp/csms-sessions`, and an existing directory's mode is not checked (one the web layer creates itself is 0700).

### F18 — 2FA race conditions (Low)

Recovery-code use (`tfa.go:388`) and the TOTP last-step update are read-modify-write without a conditional `UPDATE`. Two parallel requests can redeem the same code. TOTP secrets are stored unencrypted. **Fix:** Use `UPDATE … WHERE last_step < ?` and compare-and-swap on the recovery JSON. Optionally encrypt secrets with a key from the environment. **Status:** Fixed 2026-10-19 for both races; the encryption option is not taken. Accepting a second factor is now one conditional write in every case: `Store.AdvanceTFALastStep` grants a TOTP step (`UPDATE … WHERE user_id = ? AND (totp_last_step IS NULL OR totp_last_step < ?)` — the `IS NULL` arm is a fresh enrollment), and `Store.SetTFARecoveryCodesIfUnchanged` swaps the recovery-code JSON against the verbatim string the caller read, re-reading and retrying up to three times when another writer landed first (`admin/tfa.go`, `db/repo_tfa.go`). The record a request holds is now only a fast path that skips obvious replays; it no longer decides, which is what let two parallel requests redeem one code — the comment at `tfa.go` claiming recovery codes were single-use described an intention the code did not have. Regression: `TestSecondFactorAcceptsEachCodeOncePerRead` (one read, two attempts with the same code, then the same for a TOTP step), `TestAdvanceTFALastStepGrantsOneWriter`, `TestRecoveryCodesCompareAndSwapLosesTheSecondWriter` — all three verified to fail when either grant is forced open. Not done: TOTP secrets stay unencrypted at rest. That half wants its own change, because a nonce and GCM tag do not fit MariaDB's `VARCHAR(64)` column, so it needs a widening migration in both dialects rather than riding in with this one.

### F19 — Token in the query string (Low, Req-change)

`params.go:91` accepts `token` from the URL (REDCap compatibility), so tokens end up in proxy and access logs. **Fix:** Accept the token from the POST body only. If GET compatibility is required, scrub `token=` from the nginx log format. **Status:** Fixed 2026-10-19 by the first option, taking the Req-change (REQ-API-009, REQ-API-010, DEV-API-30): the data API reads `token` from the request body only and `GET /api/` answers 405. A `token` that still arrives in a query string is refused as a 400 naming the body, before any lookup and without echoing the value — anything else would answer `Invalid token` for a credential nobody read, which §3.1 already forbids for every other request-shape problem (REQ-API-011). Parameters other than `token` keep their query-string fallback: the finding is about the secret, not about URL ergonomics. The log-scrub alternative became unnecessary rather than skipped — both reference proxies already refused a non-`POST` on `/api/` (`limit_except POST`, `REQUEST_METHOD !=POST → 403`, INSTALL.md §11), so this moves an edge promise into the component that has to keep it, and no supported deployment path loses a call. One thing it deliberately does not cover: the invite and reset link still carries its single-use token as `/set-password?token=…`, because an email click can only be a GET — REQ-AUTH-049 stays, re-pointed at the web server's logs. Tests: `api/internal/dataapi/token_in_body_test.go` (a valid token read out of a log line buys nothing; the body shape every recorded caller uses still authorizes; GET is refused with the fix named, not as a credential failure), plus the inverted parser and routing cases in `params_test.go`, `form_test.go` and `httpapi_test.go`.

### F20 — Fail-open role default (Info, Req-change)

A member with no role holds `edit_survey_responses`, `export_full` and `project_admin` (REQ-AUTH-022, `dataapi/auth.go:198`). Forgetting to assign a role therefore grants everything. **Fix:** Consider requiring an explicit role, or defaulting to no access, and show a warning in the UI for role-less members.


## User page flow

The screen "project overview" page, after logging in should only show a single panel (plus header and footer). If an is_admin user is logged in the header should have a button "Control Panel" (all admin related setting are on a separate page "Control Panel", like setting up permissions and roles for users). In the project overview middle panel is a table with projects the current user has access to, as rows including the stats for each projects in columns. Selecting one project (click on project name) should open that projects "project page" with a left side panel with options "Setup", "Record Status Dashboard", and "Export". On the right-hand panel show the corresponding page (Setup, Record Status Dashboard, Export). Options on the left side panel should only appear if the user has permissions.

## Role adjustment

A projects role has permission groups for "data access" and "export". In an arm permissions are specific to each individual instrument and event. The user interface displays a "Define/Edit a roles" as a table (per arm). Each row of the table are the permissions for an instrument (event). Columns display radio buttons for data access and export. Additional permission are coded as checkboxes. a) delete a records instrument (delete the instruments field values), b) edit already collected surveys.

Define/Edit a role for your project with name like "data manager", "data-entry", "controller", etc.. 
Each role stores permissions by arm like this:

```
┌────────────────────┬───────────────────┐
│ Permissions arm_1  │ Permissions arm_2 │   
├──────────────┬─────┴───────────────────┴───────────────────────┬────────────────────────────────────────┐
│              │ data access                                     │ export                                 │
│  instrument  ├────────┬──────┬──────┬────────────┬─────────────┼──────┬────────────┬─────────────┬──────┤
│  (event)     │ no     │ read │ view │ delete     │ edit survey │ none │ de-        │ no-         │ full │
│              │ access │ only │ edit │ [checkbox] │ [checkbox]  │      │ identified │ identifiers │      │
├──────────────┼────────┼──────┼──────┼────────────┼─────────────┼──────┼────────────┼─────────────┼──────┤
│ instrument 1 │ (O)    │ ( )  │ ( )  │    [ ]     │     [ ]     │ (0)  │ ( )        │ ( )         │ ( )  │
│ (baseline)   │        │      │      │            │             │      │            │             │      │
├──────────────┼────────┼──────┼──────┼────────────┼─────────────┼──────┼────────────┼─────────────┼──────┤
│ instrument 1 │ ( )    │ (O)  │ ( )  │    [ ]     │     [ ]     │ ( )  │ ( )        │ (O)         │ ( )  │
│ (followup)   │        │      │      │            │             │      │            │             │      │
├──────────────┼────────┼──────┼──────┼────────────┼─────────────┼──────┼────────────┼─────────────┼──────┤
│ instrument 2 │ ( )    │ ( )  │ (O)  │    [X]     │     [X]     │ ( )  │ ( )        │ ( )         │ (O)  │
│ (baseline)   │        │      │      │            │             │      │            │             │      │
├──────────────┼────────┼──────┼──────┼────────────┼─────────────┼──────┼────────────┼─────────────┼──────┤
│ instrument 2 │ ( )    │ ( )  │ (O)  │    [X]     │     [X]     │ ( )  │ ( )        │ ( )         │ (O)  │
│ (followup)   │        │      │      │            │             │      │            │             │      │
└──────────────┴────────┴──────┴──────┴────────────┴─────────────┴──────┴────────────┴─────────────┴──────┘
```

Survey links should also be keyed by events. For example an instrument enabled for several events will have a different survey link for each event.


## Later: bcrypt password improvements

The bcrypt algorithm requires a password with a maximum length (72b). Switch to Argon2 (Argon2id?) with buildin libraries that do not have that limitation. Use for golang the official golang.org/x/crypto/argon2 package.

**Status:** Done 2026-10-11 — argon2id via `golang.org/x/crypto/argon2` (`api/internal/passhash`), PHC-encoded at RFC 9106's second recommended setting (64 MiB, t = 3, p = 4); no bcrypt fallback, since no installation holds local accounts yet; password upper bound 1,024 bytes (DEV-AUTH-16, F12).

A general recommendation is to switch from stateful sessions to JWTs or opaque tokens with cryptographically signed JSON Web Tokens (JWTs) for stateless architectures. Is this possible for the php session part of the Clara application? Can this include refresh token rotations with short-lived access tokens (e.g., 15 minutes) and longer-lived refresh tokens? Token rotation should be automatic, where every use of a refresh token invalidates the old one and issues a new pair to detect and mitigate token theft. After this change the /api endpoint should still use the tokens linked to user permissions. 

Answer: Possible, but not adopted. The recommendation targets clients that call resource servers directly. In CLARA the browser talks only to PHP, and the API re-reads the acting user on every call, so a signed token would save no lookup. Refresh-token rotation with reuse detection needs server-side state anyway. And the session holds things a readable token must not, such as the cached project token and the PKCE verifier. The same properties are delivered on the existing opaque session instead: short-lived credentials, automatic rotation, theft detection and revocation (owner decision, DEV-AUTH-17).

**Status:** Done 2026-10-11 (`Authentication_Authorization_Design.md` §3.1, REQ-AUTH-015/072…075):
- the session ends after 30 minutes without a request, and 8 hours after sign-in;
- its id is replaced every 15 minutes; an old id still works for 60 seconds (requests in flight), and after that its use counts as theft: every session of the account ends and `session_replay_detected` is audited;
- a per-account session epoch lets password changes and resets, disables and two-factor resets sign the account out everywhere, without the API storing sessions;
- production refuses a non-`Secure` cookie, and the cookie is named `__Host-…`.

The `/api/` endpoint is unchanged: its project tokens are still linked to the user's permissions, which are resolved at call time.

Does it makes sense to add OIDC Authorization Code Flow with PKCE to Clara?

## General question

Check if other functionality in the api/ (golang) can be implemented by using official packages.

## Export features

Does the export correctly uses double quotes for double quoted strings and string that contain commas? Is there an option to export using semi-colons (';') instead of commas? Export as semi-colon should be a default if the language is nb/nn (european languages use comma instead of dot for numeric values, also taken care of?).

**Status:** Done 2026-10-11. Quoting already followed standard CSV rules (Go `encoding/csv`), and the export page already offered a semicolon delimiter. Added: REDCap's `decimalCharacter` on both API surfaces (REQ-EXP-015); an optional UTF-8 byte-order mark on the UI download so Excel reads `æøå` correctly (REQ-EXP-016); semicolon, decimal comma and the mark pre-selected on the export page for `nb`/`nn`, while the API keeps REDCap's defaults (REQ-UI-020). Fixed on the way: `csvDelimiter` is limited to REDCap's set, including `tab` by name (the data API had read `tab` as the letter `t`), and label headers now get formula neutralization (REQ-EXP-013, DEV-EXP-6).


## Corrections for interface

Add a new field type for Design that is "Checkboxes" (next to Dropdown and Radio buttons). For checkboxes several columns need to be exported using the three underscores notation (checkbox01___1 for the first choice field).

In the Designer the "Add field" form warns the user if "Field name" uses uppercase characters ("Match the requested format"). Instead change the field name to a working field name by making everything lowercase and replace special characters with underscores.

In mode production I got an error message "Something went wrong. Please try again; if it continues, contact your administrator." after pressing "Commit staged changes". I am adding two more fields in Design for an instrument "demographics". The dialog "Commit the staged changes" shows:
"Non-breaking changes    field_added demographics.features_1   field_added demographics.homested". There was already one field in the form with "#" "-2" (dropdown). The new fields are text (homested) and radio (features_1).

The "Section header" is currently a field property (next to field note). This should instead be a field type "descriptive". Such a field only has a field name and a field label (no value). Use a larger font when displaying the field label on an instrument (both normal and survey forms).

Trying to make another field the first field in the first instrument I get an error message: "The form contains invalid values: reordering would move the record identifier field (GD-8)". Make this not an error but a warning dialog that the user can "accept". Risk is that already collected data becomes orphaned in the database. It should work to undo this again by moving the original field (identified by its field name) back to position 1.

Does starting the e2e/dev.. script check if there is already a running api golang executable?

Currently uploading the provided translations (nn.json and nb.json) can only be done by the API. Allow the admin on the Control Panel's "Translations" page to export and import a spreadsheet for a target language. Uploading a new table should overwrite the included translation but keep entries that are not in the uploaded table. A table should only add to the Translation column (not to the key column).

A project feature (permissions project admin) should be either "Auto-name" (using numeric ids) or "type record_id". This changes the type of the first field in the first instrument. In both modes the record_id field should be unique in the project (also across arms). The Record Status Dashboard should show the correct field based on this project setting (not both).

Renaming the first arm in a project (no other arm exists) to "no_treatment" I get an error: "Something went wrong. Please try again; if it continues, contact your administrator.".

For error message in the web interface "Something went wrong. Please try again; if it continues, contact your administrator." provide more detailed error information to support debugging.

Add a list of properties for each field. The only property currently is "@READONLY". If a field has such a property as "Field Annotation" the API can still enter values. The user (form and survey) can only see but not change/enter the content (inactive).

On the Record Status Dashboard I get an error message: "Nothing was saved: some values are not valid. The reasons are shown below each field.". Nothing is displayed below any of the fields.

On the Design page (lists instruments) add a button to each instrument to enable this instrument as a "Repeating Instrument" for one or more events. In the Record Status Dashboard such a repeating instrument can be opened with "+" and filled out a second time (as repeating_instance == 2, first form is repeating_instance == 1 etc.).

Designer screen feature: Fields should be movable to a specific position across instruments in a project. In the Designer, the Fields of <project> has an "Edit" and a "Remove" button. Add a new "Move" button that opens a modal dialog specific to the current field. With a selection dropdown for all instruments (in the project, select current instrument) and a dropdown of all fields in that selected instrument. The dialog should allow the user to "Move the current field before the selected field" out of the current instrument into the target instrument (can also be the current instrument).

The form for a record generates an error on "Safe": "The form contains invalid values" without alerting the user to what values are invalid. Mark the form fields "invalid" and mention the field description of the first field generating the message.

Add an export as csv function to the Audits page. As Audits might be multi-GB in size warn the user for large exports (more than 1GB). 

**Status:** Done 2026-10-13 — the Audits page exports the trail its filter bar selects (log type, project, user, event type, from/to) as CSV inside a ZIP, every matching entry whatever the listing's pagination (REQ-AUD-031, REQ-API-158: `GET /api/v1/audit/export`, streamed end to end per REQ-TECH-011; each export records one `audit_export` entry — filters and counts, no values). Above an estimated 1 GiB the page asks first, naming the size (`estimate=1`, REQ-AUD-032); a failed estimate starts the export unwarned rather than blocked (REQ-UI-057). Tests: `api/internal/admin/audit_export_test.go`, `tests/php/audit_export_test.php`, `e2e/tests/audits-export.spec.ts`.

Make the "Projects" page the first open tab in the Control Panel.

**Status:** Done 2026-10-13 — Projects is the first entry of the Control Panel's left panel and the section `/admin` opens on; Users follows it (REQ-UI-047, `User_Interface_Design.md` §5; `Clara\Navigation::adminSections()`). Tests: `tests/php/control_panel_test.php`.

Close all API Documentation drawers but keep the Data API open (and move it to the first position).

Feature: Add a Sankey plot to the top of the API Documentation page that displays the information from the docs/index.md table (linking codes to relevance). Group the codes at two levels, first by thematic area (suitable for end-users at a hospital doing research studies) and a second grouping by Requirement/Plan/Design. If there is space figure out how to link each code to a test as well. Use the frontend javascript library d3.js to create the sankey diagram.

Bugfix: The Move a field function does not re-populate the "Move before" dropdown when the user switches to a different instrument in the first dropdown. Fix this issue. 

Feature: Create a new web/ page "Training", that is linked on the first project selection screen header (next to "Control Panel"). This application should show bootstrap cards for a number of training plans. Each training plan is shows with a picture and a short text like "create a new project", "add a user to a project", etc.. If the user clicks on a training plan a modal opens that lists a training plan text and above the text a training plan gallery image viewer (similar to Bootstrap Image Gallery). The text of each plan and all images (in order) should be stored in individual sub-directories inside assets/ (so they are easy to add/edit). Create example plans for the above "create a new project", "create data collection forms", "collect data", "export data" and "export audit trails".

Feature: add a page to the Control Panel for admins called "Configuration Check". Use the information in INSTALL.md to create some checks that inform the user about issues with the current installation.

**Status:** Done 2026-10-13 — Control Panel → **Configuration Check** (`?section=check`, between Settings and API documentation; REQ-UI-061, `User_Interface_Design.md` §5.10). About 40 checks in four server-rated groups — PHP runtime (version, required extensions, php-ldap, proc_open and the PHP CLI for LDAP sign-ins, OPcache, request-size and memory limits), the web layer's configuration and files (APP_ENV, HTTPS, WEB_PUBLIC_URL against the address in use, `.env` mode and CHANGE_ME placeholders, session directory, writable code, unencrypted sign-in sources), the API service and host, and the database (version, character set, time zone, max_allowed_packet, bind address, the `clara-db-grants runtime` lock-down, audit partitions) — the last two from a new `is_admin` endpoint `GET /api/v1/system/check` (REQ-API-159) that reports facts, never secret values. The browser adds INSTALL.md §13.1's smoke checks (internal paths 404 from outside, asset headers, HSTS); what no process can see (firewall, certificate trust, backups) is listed to check by hand. Each row names the INSTALL.md section with the fix; hardening a development checkout lacks is Info in development and Warning/Problem in production.

Feature: Switch from the current set of funding sources to a more appropriate set for Oslo Sor Ost. Here is the list of hospitals in Helse Sor Ost:

```
Oslo University Hospital	OUS	Rikshospitalet, Ullevål, Radiumhospitalet, Aker
Akershus University Hospital	Ahus	Nordbyhagen (Lørenskog), Kongsvinger
Sykehuset Østfold	SØ	Kalnes (Sarpsborg), Moss
Sykehuset i Vestfold	SiV	Tønsberg, Larvik
Sykehuset Telemark	ST	Skien, Notodden, Porsgrunn, Rjukan
Sørlandet Sykehus	SSHF	Kristiansand, Arendal, Flekkefjord
Sykehuset Innlandet	SI	Hamar, Elverum, Lillehammer, Gjøvik, Kongsvinger (psychiatry)
Vestre Viken	VVHF	Drammen, Bærum, Ringerike (Hønefoss), Kongsberg
Sunnaas Sykehus	SUN	Nesodden (Specialized rehabilitation hospital)
```

**Status:** Done 2026-10-13 — the Control Panel's Projects form offers these hospitals as the main supporting institution, stored by short code and shown with their sites (e.g. value `OUS`, text "Oslo University Hospital, Rikshospitalet, Ullevål, Radiumhospitalet, Aker"), followed by NAT EU and Other; the previous codes (VEST, HBE, SUS, FOR, FON, UIB, UIS, HVL) are no longer offered, but a project stored under one keeps it on edit (REQ-DB-006, REQ-UI-012, `User_Interface_Design.md` §5.2). The participant name pattern is no longer displayed on that form: it is derived from the project name on create and kept unchanged on edit. Tests: `tests/php/m3_admin_test.php`, `e2e/tests/admin.spec.ts`.

## Repeating instruments

If an instrument is repeating for a specific event in the Record Status Dashboard show a dropdown on the "clara-instances" which lists "Series #1", "Series #2". If there is only a single instance or the instrument is not repeating keep the current display (bubble only).

## Overview display for a project

Only show the pattern for naming records if the project is using "Type record id". Do not show it in "Auto name" mode.

## Organize fields differently

The Setup screen functionality for "Instruments" (edit, remove and add instrument) should move to the Design screen that already shows a similar table (allows to import and to set repeating by event).


# Presentation

Start the design of a presentation of this project for a non-technical audience. Focus first on the need to replace the existing API to support a multi-hospital setup for FIONA, a system for research data capture in Radiology. Secondly focus on the api/ that is a silent component that FIONA is using to organize projects, to store intermittened information for incoming DICOM image series and users transfer requests to target research projects. Lastly introduce the web/ interface on a functional level. Organize the provided features thematically. Use illustrative screenshots from the application (with demo projects) as seen on an iPad screen. Store this presentation into a new sub-folder in docs/intro-to-Clara/. If possible create the presentation so that apples keynote.page can display it.
Add a page about authentication and authorization, explain the Hospital names and the possible authentication (list of features).

**Status:** Done 2026-10-13 — `docs/intro-to-Clara/CLARA_Introduction.pptx` (22 slides, 16:9, speaker notes on every slide; a `.pptx` that Keynote opens directly). Four parts in the order asked: why FIONA needs a new foundation for several hospitals, the silent API (incoming studies, series, transfer requests), the web interface by theme, and authentication/authorization — hospital names, sign-in methods with their protections, roles and permission levels (slides 19–21). Screenshots in an iPad frame from `screenshots/` (the capture script now also takes the project overview, roles, users, two-factor, training and sign-in form pages); the deck is generated by `tools/build_presentation.cjs` (see `docs/intro-to-Clara/README.md`).

For the presentation use medium strong font for headings (currently Avenir Next Bold, switch to from bold to medium). For screen frames that simulate iPad screens use a light gray (D1D1D1) to focus the attention of the viewer to the content, content should have the highest contrast (currently frames are black).


# Status currently 

Security findings with no fix (detail in my previous message)

F7 plaintext tokens at rest (+ REQ-API-102 re-fetch, a Req-change) · F8 shared listener / APP_ENV defaults to development / `source: oauth2` logs in with no credential / no peer-address check at the boundary — token length is now floored at 32 bytes and the reference proxy configs shipped (2026-10-18) · F13 account enumeration — one user-facing line since PHP maps both codes, but `/auth/login` still answers two codes, skips argon2id for unknown accounts, and sends reset mail synchronously · F15 email-only lockout key (the limiter maps now sweep themselves) · F18 TOTP secrets unencrypted at rest — both redemption races closed 2026-10-19 · F20 fail-open role-less member · plus the acknowledged SESSION_DIR=/tmp/csms-sessions (F17). OAuth `email_verified` is now enforced in the PHP callback (F10), though signed-assertion verification at the API boundary remains open (REQ-AUTH-076…084). Fixed 2026-10-19: F14 open redirect — backslashes and control characters now refused in one shared rule — and F19 token in the query string, where `POST /api/` is now the only way in, the token reads from the request body alone, and GET answers 405 (DEV-API-30 reverses this document's own GET clause).

"Corrections for interface" — 2 items left

- GD-8 first-field reorder is still a hard error — the doc asks for an acceptable warning dialog, undoable by moving the field back. Still errBadRequest("reordering would move the record identifier field (GD-8)") at api/internal/admin/structure.go:1819, 1866, 3934, 3986.
- Repeating instruments in the UI — no Design-page toggle to enable an instrument as repeating per event, and no "+" on the Record Status Dashboard for instance 2, 3…; nothing in web/ mentions repeating at all (the data model/API already carry repeat instances).
- Smaller: the dictionary export button delivers a bare instrument.csv, while the doc says "named zip file with an instrument.csv inside" (ExportController.php) — worth confirming zip is still wanted.

The other twelve correction items are done and verifiable in code (checkbox type, name normalization, staged-commit "-2" fix, descriptive/header types, e2e running-component check, translations spreadsheet I/O, record-naming modes, arm rename, detailed error messages, @READONLY, two export buttons, per-field save reasons).

Scattered feature requirements — 4 items left

- Performance metrics in the API (response times, memory for DB ops) — no metrics code exists at all.
- Upgradability / rolling versioned update installation (clara_v1.0.0 folder drop + admin UI to run it + DB version bump) — nothing anywhere in code or docs.
- Technical-debt list (node/nvm/composer/php/libraries with version ranges, split dev-env/api/web, added to docs/index.md) — absent from docs/.
- Minor: translation upload doesn't trigger the specified LANGUAGE_CACHE invalidation — bundles are per-session and only refresh on language switch or re-login (I18n.php, Session::cachedBundle).

Open-ended questions in the doc, never answered with a decision

- The REDCap-style aggregate import error ({"error":"The following values of redcap_event_name are invalid: …"}) is implemented under REQ-API-140: unknown event values are deduplicated and sorted in one request-level error before any batch row is applied.
- "Check if other functionality in api/ can be implemented by using official packages" — no recorded outcome.

Explicitly parked ("Later")

WebLLM admin interface via MCP — still marked Later, untouched. (The JWT question was answered/not adopted, argon2id landed, export features were done 2026-10-11.)

Everything else in the document — rate limiting with Control-Panel thresholds, named parallel auth-source racing, per-field record history, timezones, TOTP+email 2FA, per-event survey links, the role permission matrix, the project page flow, relevance classification — is implemented and traceable to REQ IDs. The security table above plus the six concrete items are the real backlog; of it, F6 and F9 have since been closed (2026-10-17, 2026-10-16), leaving F7 and F8 as the largest open ones.



## New field type "transfer" for cross-project data transfers

Add a new field type "transfer". Such a field is represented by a button to trigger its action. The button is displayed in normal data entry view, disabled in surveys. The "Choices, Calculations, OR Slider Labels" for a transfer field contains copy instructions that a) link a field on the current instrument [field] with a record in a target project (perform a create new record action) as [project][field]. Additional copy instructions transfer information from the current instrument [field] to [project][event][field] in the other project's new record as [project][event][field] (assumes field values to be copied to the target projects new record). If the target record already exists no new record is created but field values are still being copied over (update the values in the other projects record field). 

Here an example coding for the transfer button (use '#' to indicate comments till end of line, newlines and spaces for copy operations belonging to the created field):

```
# create a new record in [project] with record name [record_id] that gets the value of the current instruments [field]
create_record [project][record_id] [field]
# copy the value of the current instruments field to the new records [event][place_for_field1]
copy [field]  [project][baseline][place_for_field1]
# copy the value of the current instruments field to the new records [event][place_for_field2]
copy [field2] [project][baseline][place_for_field2]
```

Instead of "create" call this function "create_record".

Add a new function "create_project" to create a project as a copy from another template project

```
# create a new target project with name [field] from the current instruments
create_project [field] <template project>
```

If such a project exists already 'create_project' is a no-op. If the project does not exist all instruments and events from <template project> are used to setup the new project. The current user (pressing the button) is added to the target project with admin priviledges.

If optionally the [field for project token] is specified (3rd argument to create_project) a project token is created in the target project (using the current users permissions). The value of that project token is copied to a field in the current project (need to exist) [field for project token].

If optionally the [field for project id] is specified (4th argument to create_project) also the projects id is added to the current instruments [fielf for project id] field.

```
# create a new project with name [field] from the current instrument
# Use <template project> as a template for the new project (copy instruments and events, instrument/event mappings).
# Create a project token for the current user in the new project and copy the token to the local [field for project token].
# Copy the project id (target project) into the local [field for project id].
create_project [field] <template project> [field for project token] [field for project id]
```



## Next things

Translate the tutorials as well. Ok, to have only nb and nn in the .md files. Select the corresponding entry based on the users choice.

Explain: Why is the record view in audits empty even if I have opened a record in the record viewer before?

Answered and decided (2026-10-19): the **Record views** log only ever held record pulls through the data API — a record opened in the browser wrote nothing anywhere, because that table is keyed by the call's token and a browser read has none. Decided: every render of the record view now writes one `record_read` event to `audit_events` (acting user, project, record, the displayed event/instrument/instance, never values), written before the form reaches the browser so an unrecorded read is never displayed; the views table stays as specified for API pulls. Drafted into the baseline as REQ-AUD-035 with DEV-AUD-6 (`Requirements/Audit_Logging_Requirements.md`), endpoint REQ-API-167 (`Design/API_Endpoints_Design.md` §4.28), and REQ-UI-066 (the Event filter clears when the log select changes). Implemented 2026-10-19: `POST /api/v1/projects/{id}/records/{record}/read`, the record view's call before it renders, and the Audits filter coupling.

Add a simplified y axis to all clara monitoring charts (data-clara-mon-chart) on Monitoring. The y-axis should consist of two ticks at the observed max and min values for the history displayed.


## Securing php?

Disable PHP shell-execution functions that CLARA does not use as defense in depth:

```
disable_functions=exec,passthru,system,popen,shell_exec
```

Do not disable `proc_open`: LDAP authentication uses it to run parallel directory attempts.
Document the required PHP functions in the installation guide; if CLARA or a later dependency
needs a disabled function, remove that function from the list on demand after review and testing.

## Nicer graphics

The class 'card' in the Monitoring application should have a background color like RGB: 0, 120, 151 RGB: 145, 50, 36 RGB: 0, 92, 50 RGB: 170, 115, 11. And a white color for text.

## Simplify the Instrument controls

Functionality of the setup section for "Instruments" should move to the Design page. Controls like add instrument, edit, remove and reorder should appear in Design.

## latest findings

1. Audit entries don't share their operation's transaction

Documented: Audit_Logging_Design.md:182 (REQ-AUD-003) — "the audit INSERT is issued before COMMIT … a failure to write the entry fails the operation. No data change commits without its audit entry."

Code: in the structure/admin handlers the mutation commits on its own first, then the audit row is written separately through Writer.Insert, which runs on w.DB with no surrounding transaction (audit.go:177-189). Verified directly for arm creation: structure.go:492 calls Store.AddArm (commits inside), and only :498 calls h.Audit.Insert. The auditor counts ~12 such sites across structure.go, projects.go, roles.go, users.go, members.go, and notes the data path does it correctly (InsertTx, e.g. record_import.go:672, completion.go:263) — so the correct pattern exists in the codebase and just isn't used here.

Consequence: a crash or DB error between commit and audit insert leaves the change applied with no trace, silently. For a system whose compliance story rests on an append-only trail, that's the guarantee breaking in its quietest direction.

Fix: route those writes through InsertTx inside the mutation's transaction (the mechanism already exists), rather than weakening REQ-AUD-003.

Fixed: all sixteen administration-handler sites now write change and entry in one transaction (`admin/audit_write.go` helpers over new `*Tx` repository twins); `admin/audit_write_test.go` fails if a change commits while the audit write errors.

2. Year rollover is never triggered by a write

Documented: Audit_Logging_Design.md:225 — the rollover check runs at startup and on the first audit write after a calendar-year change, before that write proceeds.

Code: EnsureYear (audit.go:272) holds the in-memory latch and does the work, and its own comment says to call it "at process startup and before any audit write batch". Neither InsertTx nor Insert calls it — on SQLite each write lazily creates that year's table via ensureTableTx, so SQLite self-heals; on MariaDB the write path does nothing at all. Call sites are startup plus three read/admin handlers (admin/queries.go:514, :775, audit_export.go:43), i.e. only someone opening the Events log clears the latch.

Consequence: across the year boundary, audited writes on MariaDB have no path that provisions the new year before inserting. How hard it fails depends on one detail I did not get to confirm — whether rolloverMariaDB leaves a MAXVALUE partition. The install schema is created unpartitioned with per-year PARTITION BY RANGE applied by the rollover check (migrations/mariadb/0001_schema.sql:241-261, comment at :242-243, :257-259), which fits the reported failure mode but doesn't prove it. No catch-all partition means inserts error out and audited operations fail outright; a MAXVALUE partition means rows land there and the year just never gets its own partition. Either way the documented trigger is missing.

Fix: check the latch on the write path — outside the caller's transaction on MariaDB, since DDL commits (audit.go:270-271 says so itself). Worth confirming rolloverMariaDB's partition list before deciding how urgent it is.

Fixed, and the open question answered: `Audit_Logging_Design.md` §6.1 mandates **no** `MAXVALUE` partition ("a MAXVALUE guard would block later ADD PARTITION"), so the severe branch was the real one — an unprovisioned year rejects its inserts outright rather than quietly misfiling them. The check now runs ahead of every request (`httpapi.rolloverGuard`, before any handler transaction) and again in `Writer.Insert` for non-HTTP callers; `InsertTx` still performs no DDL, asserted by a test that would catch it committing the caller's transaction. Also closed on the way: SQLite created a new year's table without rebuilding the UNION ALL view, so its rows were unwritable-to-readers until something happened to call `EnsureYear`, and a rollback of the transaction that created them left the writer believing they still existed.



1. Chronological comparison silently degrades to string comparison

Documented: Data_Validation_Design.md:238 — two valid date-times compare by "chronological comparison of absolute instants"; REQ-VAL-041 (Requirements/Data_Validation_Requirements.md:113) makes the rule binding: "MUST compare absolute instants (stored wall time + offset)".

Code: canonicalInstantRE (expr.go:1056-1057) puts no ? on its offset groups, so the ±HH:MM suffix is mandatory — while the comment directly beneath it (:1059-1061) promises "with or without the ±HH:MM collection offset; a missing offset reads as UTC". An offset-less value therefore fails to parse, and expr.go:963-968 falls through to compareStrings.

Consequence: byte-wise comparison decides date questions. 12:00 +02:00 = 10:00 — the same instant — is false; 11:00 -0400 < 14:00 is true, though 15:00Z is not before 14:00Z. I traced every committed corpus case through that code path and they match the wrong answers exactly (branching_corpus.json:440, :450 = false; :460 = true) against hand-written intent that says otherwise (logic_corpus_test.go:119, :124 = true; :129 = false, "// 15:00Z vs 14:00Z"). Cases where both operands carry offsets do work (:470 = true), so ordinary testing reads as green.

Why it survived — arguably the worse finding: the oracle is self-certifying. TestBranchingCorpus asserts the evaluator against testdata/branching_corpus.json (:243, :255), and that file is written by TestGenerateBranchingCorpus, which computes expectations with EvalLogic (:262-268). The only tie back to the hand-written cases is a count check (:240) — the declared Expected: literals are never compared, so they are inert documentation. UPDATE_CORPUS=1 rewrites reality into the expectations and CI stays green. Per the file header (:10-16) this same corpus is what web/assets/js/branching.js is held to, so a wrong expectation is wrong in both languages by construction.

Fix: make groups 3–4 optional with a missing offset defaulting to UTC as the comment already claims; re-derive those four date cases from reviewed intent rather than regeneration; and have the test compare computed against declared Expected so the corpus stops attesting to itself. The JS evaluator moves in the same change.

2. Two parsers implement two grammars for one documented language

Documented: Data_Validation_Design.md:234 — "single normative definition; every evaluator MUST implement them", reinforced by REQ-VAL-044 (Requirements:111), with §7.2 (:224-230) defining rejection solely as "not well-formed per the §7.1 grammar".

Code: branchParser.parseComparison (expr.go:608-621) parses an operand and then unconditionally checks for a comparison operator, consuming a right-hand operand — and its operand may be a parenthesised group or a function call. logicParser.parseComparison (:1157-1191) does the opposite: it returns immediately for tokLParen (:1173) and tokIdent (:1175) without ever looking for an operator, its own comment asserting "the grammar never compares one with an operator, so nothing follows it" (:1155-1156). Trailing tokens then fail the EOF check.

Consequence: the design-time validator accepts forms the runtime evaluator rejects — ([a] = 1) = 1, and per the pass is_blank([x]) = 1. An expression can be saved into a field's branching logic and only fail later on the evaluation path, where it gates data entry and export filtering. That is the dangerous direction for a validation rule: it fails open, or fails at display time rather than at save time.

Fix: one grammar in both places — either let logicParser treat a call or group as a comparable operand, or reject those forms in branchParser and say so in §7.1 — then regenerate the corpus from reviewed expectations.

**Status:** Fixed 2026-10-22. One grammar, in the direction `REQ-VAL-029` already words it — comparisons are "between a reference or a constant" — so `branchParser` no longer takes a group or a function call as a comparison operand (`parseComparison` / `parseSimpleOperand`). That is the grammar `logicParser` and `web/assets/js/branching.js` already implemented: two of the three evaluators were right and the design-time validator was the outlier. `Data_Validation_Design.md` §7.1 now states the operand rule and §7.2 names the case, so the choice is recorded rather than implied. Guards: `TestBranchingGrammarsAgree` sweeps ~1 000 composed expressions and fails if `ValidateBranching` and `CompileLogic` disagree on accept/reject; four hand-declared cases (`err_group_compared`, `err_call_compared`, `err_call_compared_neq`, `err_call_as_operand`) joined the shared corpus as `want_err`, so `branching.js` is held to them too — verified 102/102 by running the corpus against the module directly. The regeneration appended only those four and rewrote no existing expectation, which matters given the self-certifying-oracle finding above. No committed expression in the repository used a rejected form, so nothing stored needs migrating.


Support for OpenID Connect (PingFederate). PingFederate supports OAuth2 and OpenID Connect (OIDC). Check the implementation against the example in https://github.com/pingidentity/pingfederate-go-client.git.

Use golang.org/x/oauth2 package for handling Authorization code flow.
Use coreos/go-oidc client library for provider discovery and ID token verification.


One thing worth fixing regardless of OIDC: logout is local-only (Auth.php:457-466), so an IdP-side revocation leaves a CLARA session alive until its bounds expire — up to 8 hours, or less with the default idle timeout. The endpoint-discovery cache assignment in Oauth.php has been fixed; its cache is per request, so authorization, token, and userinfo lookups now share one discovery fetch.


## Ability to export and clean up projects from the system

Support exporting and importing a project using ODM-XML (operational data model of CDISC - Clinical Data Interchange Standards Consortium).

Support deleting of a project in any mode, warn the user and inform about CDISC export.

## Record status dashboard header improvements

The record status dashboard shows an event dropdown followed by a list of instrument buttons. Change this display to a table with instruments as rows and events as columns. Each table entry should be either empty (if the instrument is not enabled for the event) or have the bubble (button) to switch to that instrument.


## Adjust the notes field

Field of type notes should display as multi-line (5 lines) text area HTML areas.


## Authentication setup test page

To simplify authentication setup, create an administrator-only page that lists the configured LDAP and OAuth/OpenID Connect sources and tests the settings from `.env.example`. Allow an administrator to enter test credentials for LDAP and to complete the normal interactive OAuth/OIDC sign-in flow. Show useful connection stages and allowlisted identity/group claims returned by the endpoints. Do not render or log passwords, client secrets, authorization codes, access tokens, or ID tokens. Provider or directory roles are diagnostic information only and do not grant CLARA permissions; diagnostic tests must not create a CLARA login.


# Project interchange (CDISC ODM XML)

A project on this platform should be exportable to, and importable from, CDISC ODM XML (the Operational Data Model of the Clinical Data Interchange Standards Consortium), so that a study definition and its collected data can move between CLARA and another clinical system without a hand-made converter. "Project" here means one project's structure and records — not the CLARA installation itself.

The file carries both halves ODM defines for this: the metadata (the study, its events, its instruments and fields with their choice lists) and the clinical data (each record's values, grouped by event and by repeat instance). Import creates a new project from such a file; it never rewrites an existing one.

This is an administrator's function, not an ordinary member's: a whole-study interchange file is a bulk copy of everything a study holds, in or out. On the project's Export page, installation administrators can select ODM 1.3 or 2.0 and export the project and data as CDISC ODM XML; ODM 1.3 remains available and is selected by default. Project members do not see that control. In the Control Panel's New Project flow, an administrator can import an ODM 1.3 or 2.0 XML file as a new project; the importer detects the version from the document. The administrator supplies the new project's name, supporting institution, investigator, and other project metadata on the page; those entries take precedence over metadata in the file. The two tabular export formats above (CSV raw, CSV labels) are unchanged and stay what every REDCap-compatible caller sees.

**Status:** Implemented on the administration API and administrator-only web UI — `GET /api/v1/projects/{id}/export/odm` and `POST /api/v1/projects/import/odm`, both restricted to an installation administrator (REQ-ODM-001/002, routes in `Design/API_Endpoints_Design.md` §4.29). The Export page provides ODM 1.3 and 2.0 selection and lets the administrator export the project with its data or the project alone (REQ-ODM-066), and the Control Panel's New Project flow imports either version and provides project metadata entry (REQ-ODM-005/006/064). Mapping, dialect and losses are normative in `Design/ODM_Interchange_Design.md`; the format's own requirements are `Requirements/ODM_Interchange_Requirements.md`. Import creates a new project rather than updating one through the staging set (DEV-ODM-4). DEV-ODM-1 records that ODM is a third format beside the two named above; DEV-ODM-3 that CLARA-only design attributes (branching logic, the sensitivity flags, transfer instructions) travel in a private extension namespace because ODM has no element for them.

Feature: ODM supports versions 1.3 and 2.0. Allow the user to export a project without exporting the already collected records.


## LOINC, HL7 messages and BioPortal - integration with ontologies

Additional identifiers either on the level of instrument or field. Consist of a i) code, ii) a human readable sentence and iii) the ontology this code comes from (like LN for LOINC).

A field and its value (observation) can therefor be represented in HL7 as (local representation and LOINC code equivalents):

```
OBX||age^Age inside this project^OUS|21612-7^Age^LN||42||
```

## Commentary

A study defines its internal, hospital specific codes (fields), collect data using these fields etc.. As a new project page Clara should allow project admin users to enrich their projects data model by linking each field with an external code (e.g. from LOINC on BioPortal). Assume that such a mapping of internal to external codes may need qualifiers (Exegesis over summary). Document this in the format of a commentary, an analytical study and line-by-line exposition of the internal fields name and label text (add author and date for each commentary entry automatically as smaller font footnote to the comment). If a user edits the commentary add that user as a new line footnote.

Style the internal field texts using font league_gothic (web/assets/vendor/fonts/league_gothic/). Use Geist for the commentary the user enters. Use contenteditable="true" to make the comment field directly editable.

Make the commentary information exportable as an accessory project file.


## FHIR

Clara should be able to work as a FHIR server (sending participant data to recipients) and as a FHIR client (receiving data through a FHIR connections).

## Micro-Animations

Subtle hover effects, smooth scroll transitions, and gentle feedback on buttons make the experience feel tactile and alive.

Example: If we have a placeholder for a form field and the user starts typing the placeholder disappears. Add a smaller font top left aligned span. As the placeholder blends out the same text blends in into the top left aligned span. As the user types that text displays now the fields placeholder text.

If we select a project on the first page the project should grow slightly (bounce and afterwards grow and become transparent) before the page displays the project.

## Visual appearence

To add more information to the dots (using color and three states currently) use a square arrangement of 3x3 round equally spaced dots on a transparent background. Border dots should touch the border. Indicate status using color as before but use highlighted dots to show the level of completion of an instrument. Fill in dots from the bottom to top, left to right. All fields have a value should result in all dots highlighted. For highlighting dots use a two level intensity (brighter highlighted and darker intensity else).

If an instrument or field is not complete (100%) at least one of the dots will stay off, regardless of how close it is numerically. If even a single field has a value at least one dot is on. 


```css
:root {
    --fill-color-off: light-dark(#AAA, #555);
    --fill-color-on: light-dark(#555, #AAA);
    --line-color: #FFF;
    --line-width: 12;
    --fill-opacity: 0.8;
}

svg.counter path {
    fill: var(--fill-color-off);
    stroke: var(--line-color);
    stroke-width: var(--line-width);
    fill-opacity: var(--fill-opacity);
}

svg.counter-0 path.index-3 {
    fill: var(--fill-color-on);
}
svg.counter-1 path.index-6,
svg.counter-1 path.index-3 {
    fill: var(--fill-color-on);
}
svg.counter-2 path.index-6,
svg.counter-2 path.index-3,
svg.counter-2 path.index-0 {
    fill: var(--fill-color-on);
}
svg.counter-3 path.index-6,
svg.counter-3 path.index-3,
svg.counter-3 path.index-0,
svg.counter-3 .index-4 {
    fill: var(--fill-color-on);
}
svg.counter-4 path.index-6,
svg.counter-4 path.index-3,
svg.counter-4 path.index-0,
svg.counter-4 path.index-4,
svg.counter-4 path.index-7 {
    fill: var(--fill-color-on);
}
svg.counter-5 path.index-6,
svg.counter-5 path.index-3,
svg.counter-5 path.index-0,
svg.counter-5 path.index-4,
svg.counter-5 path.index-7,
svg.counter-5 path.index-1 {
    fill: var(--fill-color-on);
}
svg.counter-6 .index-6,
svg.counter-6 .index-3,
svg.counter-6 .index-0,
svg.counter-6 .index-4,
svg.counter-6 .index-7,
svg.counter-6 .index-1,
svg.counter-6 .index-5 {
    fill: var(--fill-color-on);
}
svg.counter-7 .index-6,
svg.counter-7 .index-3,
svg.counter-7 .index-0,
svg.counter-7 .index-4,
svg.counter-7 .index-7,
svg.counter-7 .index-1,
svg.counter-7 .index-5,
svg.counter-7 .index-8 {
    fill: var(--fill-color-on);
}
svg.counter-8 .index-6,
svg.counter-8 .index-3,
svg.counter-8 .index-0,
svg.counter-8 .index-4,
svg.counter-8 .index-7,
svg.counter-8 .index-1,
svg.counter-8 .index-5,
svg.counter-8 .index-8,
svg.counter-8 .index-2 {
    fill: var(--fill-color-on);
}
```

```html
<svg id="draw" style="width: 1em; height: 1em;" viewBox="0 0 590 590" class="counter counter-2">
    <path class="index-0" d="M456.5098103252078,385C470.34641376694384,385,484.18301720867976,385,498.0196206504158,385C511.8562240921517,385,525.6928275338877,385,539.5294309756237,385C553.3660344173596,385,567.2026378590955,385,573.3813244510097,387.06708580912726C579.560011042924,389.13417161825447,578.0807807850164,393.2683432365089,576.6015505271088,397.4025148547633C575.1223202692012,401.5366864730178,573.6430900112937,405.6708580912723,571.8545181782666,409.95577651192224C570.0659463452395,414.2406949325721,567.968032937093,418.6763601556176,565.8701195289464,423.112025378663C563.7722061207998,427.54769060170844,561.6742927126531,431.9833558247539,559.3640447074346,436.30552584111666C557.053796702216,440.62769585747947,554.5312140999255,444.83637066715966,552.0086314976351,449.0450454768399C549.4860488953445,453.25372028652004,546.963466293054,457.4623950962002,544.2406960184136,461.5373087796415C541.5179257437732,465.6122224630826,538.5949677967828,469.5533750202848,535.6720098497924,473.49452757748696C532.749051902802,477.4356801346892,529.8260939558115,481.3768326918915,526.7170231779115,485.16524639606513C523.6079524000116,488.9536601002388,520.3127687912021,492.5893349513838,517.0175851823926,496.225009802529C513.7224015735832,499.86068465367407,510.4272179647737,503.49635950481917,506.96178873479647,506.96178873479647C503.49635950481917,510.4272179647737,499.86068465367407,513.7224015735832,496.22500980252903,517.0175851823926C492.589334951384,520.3127687912021,488.9536601002389,523.6079524000115,485.16524639606524,526.7170231779115C481.37683269189165,529.8260939558114,477.43568013468945,532.7490519028019,473.4945275774873,535.6720098497922C469.55337502028516,538.5949677967825,465.61222246308307,541.5179257437729,461.5373087796418,544.2406960184134C457.46239509620074,546.9634662930538,453.25372028652055,549.4860488953442,449.0450454768404,552.0086314976347C444.8363706671602,554.5312140999253,440.6276958574801,557.0537967022157,436.73844003198997,559.1592915441679C432.84918420649984,561.2647863861201,429.27934736519984,562.9531934677342,425.70951052389995,564.6416005493483C422.13967368259995,566.3300076309622,418.5698368413,568.0184147125763,416.78491842065,561.1665006786253C415,554.3145866446745,415,538.9223514951585,415,523.5301163456428C415,508.1378811961269,415,492.745646046611,415,477.3534108970952C415,461.9611757475793,415,446.5689405980634,415,431.1767054485476C415,415.78447029903174,415,400.3922351495159,421.918301720868,392.6961175747579C428.8366034417359,385,442.6732068834719,385,456.5098103252078,385"></path>
    <path class="index-1" d="M456.5098103252078,205C470.34641376694384,205,484.18301720867976,205,498.0196206504158,205C511.8562240921517,205,525.6928275338877,205,539.5294309756237,205C553.3660344173596,205,567.2026378590955,205,574.294749483102,205.48576613727678C581.3868611071084,205.9715322745536,581.7344809133855,206.94306454910716,582.5044144332995,209.80868956734233C583.2743479532136,212.67431458557755,584.4665951867646,217.4340323474943,585.6588424203158,222.1937501094111C586.8510896538669,226.9534678713279,588.043336887418,231.71318563324465,588.9994466609177,236.51987405636726C589.9555564344174,241.32656247948987,590.6755287478658,246.18022156381824,591.3955010613141,251.0338806481466C592.1154733747625,255.88753973247495,592.8354456882107,260.7411988168033,593.31581367813,265.6184568672066C593.7961816680491,270.4957149176098,594.0369453344393,275.39657193408783,594.2777090008295,280.2974289505659C594.5184726672197,285.19828596704394,594.7592363336098,290.099142983522,594.7592363336098,295C594.7592363336098,299.900857016478,594.5184726672197,304.80171403295606,594.2777090008295,309.7025710494341C594.0369453344393,314.6034280659121,593.7961816680491,319.50428508239014,593.31581367813,324.3815431327933C592.8354456882107,329.25880118319657,592.1154733747625,334.1124602675249,591.3955010613141,338.96611935185325C590.6755287478658,343.8197784361817,589.9555564344174,348.6734375205101,588.9994466609178,353.4801259436326C588.0433368874181,358.2868143667551,586.851089653867,363.0465321286717,585.658842420316,367.80624989058833C584.466595186765,372.565967652505,583.2743479532138,377.3256854144217,582.5044144332996,380.19131043265696C581.7344809133856,383.05693545089224,581.3868611071085,384.0284677254461,574.294749483102,384.5142338627231C567.2026378590955,385,553.3660344173596,385,539.5294309756235,385C525.6928275338877,385,511.8562240921517,385,498.0196206504158,385C484.18301720867976,385,470.34641376694384,385,456.50981032520787,385C442.6732068834719,385,428.8366034417359,385,421.918301720868,377.5C415,370,415,355,415,340C415,325,415,310,415,295C415,280,415,265,415,250C415,235,415,220,421.918301720868,212.5C428.8366034417359,205,442.6732068834719,205,456.5098103252078,205"></path>
    <path class="index-2" d="M425.7095105238997,25.35839945065156C429.27934736519956,27.04680653226553,432.8491842064994,28.735213613879495,436.73844003198946,30.84070845583172C440.6276958574795,32.946203297783946,444.83637066715977,35.46878590007444,449.0450454768399,37.99136850236492C453.25372028652015,40.513951104655405,457.4623950962004,43.036533706945896,460.89810537068115,45.28523842415191C464.3338156451619,47.53394314135793,466.99656138444334,49.508769973479495,469.6328240978648,51.4639556550051C472.2690868112862,53.41914133653071,474.87886649884763,55.35468586746037,477.4886461864092,57.29023039839003C480.09842587397065,59.22577492931968,482.70820556153217,61.16131946024933,485.8309328308854,63.776683530118895C488.9536601002388,66.39204759998846,492.5893349513838,69.68723120879793,496.225009802529,72.98241481760739C499.86068465367407,76.27759842641686,503.49635950481917,79.57278203522633,506.96178873479647,83.03821126520359C510.4272179647737,86.50364049518085,513.7224015735832,90.13931534632589,517.0175851823925,93.77499019747093C520.3127687912021,97.410665048616,523.6079524000114,101.04633989976105,526.7170231779113,104.83475360393469C529.8260939558113,108.62316730810831,532.7490519028017,112.56431986531051,535.6720098497923,116.50547242251275C538.5949677967827,120.446624979715,541.5179257437732,124.38777753691727,544.2406960184137,128.4626912203585C546.9634662930542,132.53760490379972,549.4860488953447,136.7462797134799,552.0086314976352,140.95495452316007C554.5312140999257,145.16362933284026,557.0537967022161,149.3723041425204,559.3640447074346,153.69447415888314C561.674292712653,158.0166441752459,563.7722061207996,162.4523093982912,565.8701195289461,166.88797462133653C567.9680329370926,171.3236398443818,570.0659463452392,175.75930506742714,571.8545181782664,180.0442234880771C573.6430900112933,184.32914190872702,575.1223202692009,188.46331352698164,576.6015505271085,192.59748514523622C578.0807807850163,196.7316567634908,579.5600110429239,200.8658283817454,573.3813244510097,202.93291419087268C567.2026378590955,205,553.3660344173596,205,539.5294309756235,205C525.6928275338877,205,511.8562240921517,205,498.0196206504158,205C484.18301720867976,205,470.34641376694384,205,456.50981032520787,205C442.6732068834719,205,428.8366034417359,205,421.918301720868,197.30388242524205C415,189.60776485048413,415,174.2155297009683,415,158.82329455145242C415,143.43105940193655,415,128.03882425242068,415,112.64658910290483C415,97.25435395338896,415,81.8621188038731,415,66.46988365435725C415,51.077648504841385,415,35.68541335532552,416.78491842064994,28.833499321374575C418.56983684129983,21.981585287423627,422.1396736825998,23.66999236903759,425.7095105238997,25.35839945065156"></path>
    <path class="index-3" d="M235,385C255,385,275,385,295,385C315,385,335,385,355,385C375,385,395,385,405,392.6961175747579C415,400.3922351495159,415,415.78447029903174,415,431.17670544854764C415,446.56894059806353,415,461.9611757475794,415,477.3534108970952C415,492.74564604661106,415,508.13788119612695,415,523.5301163456428C415,538.9223514951586,415,554.3145866446745,414.13417161825447,562.4202105459651C413.268343236509,570.5258344472556,411.53668647301794,571.3448471003209,408.3608892135067,572.5808735073765C405.1850919539956,573.8168999144322,400.5651541984642,575.4699400754783,395.9452164429328,577.1229802365244C391.3252786874014,578.7760203975705,386.70534093187007,580.4290605586166,382.015513173146,581.8517042559153C377.32568541442197,583.2743479532138,372.5659676525053,584.466595186765,367.80624989058856,585.658842420316C363.0465321286719,586.851089653867,358.28681436675515,588.0433368874181,353.48012594363263,588.9994466609178C348.6734375205101,589.9555564344174,343.8197784361818,590.6755287478658,338.9661193518534,591.3955010613141C334.112460267525,592.1154733747625,329.2588011831967,592.8354456882107,324.38154313279347,593.31581367813C319.50428508239025,593.7961816680491,314.60342806591217,594.0369453344393,309.70257104943414,594.2777090008295C304.8017140329561,594.5184726672197,299.900857016478,594.7592363336098,295,594.7592363336098C290.099142983522,594.7592363336098,285.198285967044,594.5184726672197,280.297428950566,594.2777090008295C275.39657193408794,594.0369453344393,270.49571491761,593.7961816680491,265.61845686720676,593.31581367813C260.74119881680355,592.8354456882107,255.88753973247518,592.1154733747625,251.0338806481468,591.3955010613141C246.18022156381838,590.6755287478658,241.32656247949,589.9555564344174,236.51987405636746,588.9994466609178C231.71318563324493,588.0433368874181,226.95346787132817,586.851089653867,222.19375010941147,585.658842420316C217.43403234749474,584.466595186765,212.67431458557803,583.2743479532138,207.984486826854,581.8517042559151C203.29465906812996,580.4290605586166,198.67472131259856,578.7760203975705,194.05478355706722,577.1229802365244C189.43484580153583,575.4699400754783,184.81490804600443,573.8168999144322,181.63911078649323,572.5808735073765C178.46331352698203,571.3448471003209,176.73165676349103,570.5258344472556,175.8658283817455,562.4202105459651C175,554.3145866446745,175,538.9223514951586,175,523.5301163456428C175,508.13788119612695,175,492.74564604661106,175,477.3534108970952C175,461.9611757475794,175,446.56894059806353,175,431.17670544854764C175,415.78447029903174,175,400.3922351495159,185,392.6961175747579C195,385,215,385,235,385"></path>
    <path class="index-4" d="M235,205C255,205,275,205,295,205C315,205,335,205,355,205C375,205,395,205,405,212.5C415,220,415,235,415,250C415,265,415,280,415,295C415,310,415,325,415,340C415,355,415,370,405,377.5C395,385,375,385,355,385C335,385,315,385,295,385C275,385,255,385,235,385C215,385,195,385,185,377.5C175,370,175,355,175,340C175,325,175,310,175,295C175,280,175,265,175,250C175,235,175,220,185,212.5C195,205,215,205,235,205"></path>
    <path class="index-5" d="M181.63911078649312,17.41912649262358C184.81490804600426,16.183100085567926,189.43484580153572,14.530059924521808,194.05478355706705,12.877019763475692C198.6747213125985,11.223979602429573,203.29465906812985,9.570939441383453,207.9844868268539,8.148295744084857C212.67431458557795,6.725652046786259,217.43403234749462,5.533404813235182,222.19375010941133,4.341157579684107C226.95346787132803,3.14891034613303,231.7131856332447,1.956663112581954,236.51987405636726,1.0005533390822543C241.3265624794898,0.0444435655825545,246.18022156381824,-0.6755287478657692,251.03388064814666,-1.3955010613140928C255.88753973247503,-2.1154733747624164,260.74119881680343,-2.83544568821074,265.61845686720665,-3.3158136781299796C270.49571491760986,-3.7961816680492197,275.3965719340879,-4.036945334439376,280.2974289505659,-4.277709000829532C285.19828596704394,-4.5184726672196875,290.099142983522,-4.759236333609844,295,-4.759236333609844C299.900857016478,-4.759236333609844,304.801714032956,-4.5184726672196875,309.702571049434,-4.277709000829532C314.60342806591206,-4.036945334439376,319.50428508239,-3.7961816680492197,324.38154313279324,-3.3158136781299796C329.25880118319645,-2.8354456882107404,334.1124602675249,-2.115473374762417,338.9661193518533,-1.3955010613140935C343.8197784361817,-0.6755287478657701,348.6734375205101,0.04444356558255347,353.48012594363263,1.0005533390822536C358.28681436675515,1.956663112581954,363.0465321286719,3.148910346133031,367.80624989058856,4.341157579684108C372.5659676525053,5.533404813235184,377.32568541442197,6.725652046786262,382.015513173146,8.148295744084859C386.70534093187007,9.570939441383457,391.3252786874014,11.223979602429573,395.9452164429328,12.877019763475687C400.5651541984642,14.530059924521803,405.1850919539956,16.18310008556792,408.3608892135068,17.419126492623587C411.53668647301794,18.655152899679248,413.268343236509,19.474165552744463,414.13417161825447,27.579789454034998C415,35.68541335532554,415,51.0776485048414,415,66.46988365435726C415,81.86211880387312,415,97.25435395338899,415,112.64658910290484C415,128.0388242524207,415,143.43105940193655,415,158.82329455145242C415,174.2155297009683,415,189.60776485048413,405,197.30388242524205C395,205,375,205,355,205C335,205,315,205,295,205C275,205,255,205,235,205C215,205,195,205,185,197.30388242524205C175,189.60776485048413,175,174.21552970096823,175,158.8232945514524C175,143.43105940193652,175,128.03882425242068,175,112.6465891029048C175,97.25435395338894,175,81.86211880387309,175,66.46988365435722C175,51.077648504841356,175,35.68541335532549,175.86582838174547,27.579789454034955C176.73165676349095,19.474165552744427,178.46331352698192,18.655152899679234,181.63911078649312,17.41912649262358"></path>
    <path class="index-6" d="M50.47056902437638,385C64.30717246611233,385,78.1437759078483,385,91.98037934958427,385C105.8169827913202,385,119.65358623305617,385,133.49018967479213,385C147.32679311652808,385,161.16339655826405,385,168.08169827913204,392.6961175747579C175,400.3922351495159,175,415.78447029903174,175,431.17670544854764C175,446.56894059806353,175,461.9611757475794,175,477.3534108970952C175,492.74564604661106,175,508.13788119612695,175,523.5301163456428C175,538.9223514951586,175,554.3145866446745,173.21508157935008,561.1665006786255C171.4301631587001,568.0184147125764,167.86032631740022,566.3300076309624,164.29048947610033,564.6416005493484C160.72065263480044,562.9531934677344,157.15081579350058,561.2647863861204,153.2605369681284,559.1586783816357C149.37025814275626,557.0525703771509,145.15953733331182,554.5287614497955,140.95086252363163,552.0061788475051C136.74218771395144,549.4835962452145,132.53555890403553,546.9622399679891,128.46166822047647,544.2400828558812C124.38777753691743,541.5179257437732,120.4466249797152,538.5949677967828,116.50547242251302,535.6720098497924C112.5643198653108,532.749051902802,108.62316730810859,529.8260939558115,104.83475360393494,526.7170231779115C101.04633989976128,523.6079524000116,97.41066504861618,520.3127687912021,93.77499019747107,517.0175851823926C90.13931534632597,513.7224015735832,86.50364049518087,510.4272179647737,83.03821126520357,506.96178873479647C79.57278203522628,503.49635950481917,76.27759842641682,499.86068465367407,72.98241481760734,496.225009802529C69.68723120879785,492.5893349513838,66.39204759998837,488.9536601002388,63.282976822088436,485.16524639606513C60.17390604418848,481.3768326918915,57.25094809719806,477.43568013468933,54.32799015020765,473.4945275774872C51.40503220321724,469.55337502028493,48.48207425622682,465.6122224630828,45.75930398158638,461.53730877964153C43.036533706945924,457.46239509620045,40.51395110465544,453.25372028652015,37.99136850236496,449.04504547684C35.46878590007449,444.83637066715977,32.946203297784,440.6276958574795,30.635955292565473,436.30552584111666C28.325707287346948,431.98335582475397,26.227793879200377,427.5476906017086,24.129880471053806,423.1120253786632C22.031967062907228,418.6763601556179,19.934053654760657,414.2406949325725,18.145481821733576,409.9557765119225C16.35690998870649,405.6708580912726,14.877679730798894,401.5366864730181,13.398449472891295,397.40251485476364C11.9192192149837,393.26834323650905,10.439988957076105,389.13417161825447,16.618675548990286,387.06708580912726C22.797362140904465,385,36.63396558264042,385,50.47056902437638,385"></path>
    <path class="index-7" d="M-4.277709000829532,280.2974289505659C-4.036945334439376,275.3965719340879,-3.7961816680492197,270.49571491760986,-3.3158136781299796,265.61845686720665C-2.83544568821074,260.74119881680343,-2.1154733747624164,255.88753973247503,-1.3955010613140928,251.03388064814666C-0.6755287478657692,246.18022156381826,0.044443565582554356,241.3265624794899,1.0005533390822545,236.51987405636734C1.9566631125819545,231.71318563324482,3.148910346133031,226.95346787132812,4.341157579684108,222.19375010941144C5.533404813235184,217.43403234749476,6.725652046786261,212.67431458557806,7.495585566700328,209.80868956734284C8.265519086614395,206.9430645491076,8.613138892891454,205.97153227455382,15.705250516897962,205.4857661372769C22.797362140904468,205,36.63396558264042,205,50.47056902437638,205C64.30717246611233,205,78.1437759078483,205,91.98037934958427,205C105.8169827913202,205,119.65358623305617,205,133.49018967479213,205C147.32679311652808,205,161.16339655826405,205,168.08169827913204,212.5C175,220,175,235,175,250C175,265,175,280,175,295C175,310,175,325,175,340C175,355,175,370,168.08169827913204,377.5C161.16339655826405,385,147.32679311652808,385,133.49018967479213,385C119.65358623305617,385,105.8169827913202,385,91.98037934958425,385C78.1437759078483,385,64.30717246611233,385,50.470569024376374,385C36.633965582640414,385,22.797362140904458,385,15.705250516897953,384.51423386272313C8.613138892891445,384.02846772544626,8.265519086614391,383.05693545089247,7.495585566700327,380.19131043265725C6.725652046786261,377.32568541442197,5.533404813235184,372.5659676525053,4.341157579684108,367.8062498905886C3.148910346133031,363.04653212867197,1.956663112581955,358.2868143667552,1.0005533390822547,353.4801259436327C0.044443565582554655,348.67343752051016,-0.6755287478657691,343.8197784361817,-1.3955010613140928,338.96611935185337C-2.1154733747624164,334.11246026752497,-2.83544568821074,329.25880118319657,-3.3158136781299796,324.38154313279335C-3.7961816680492197,319.50428508239014,-4.036945334439376,314.6034280659121,-4.277709000829532,309.7025710494341C-4.5184726672196875,304.80171403295606,-4.759236333609844,299.900857016478,-4.759236333609844,295C-4.759236333609844,290.099142983522,-4.5184726672196875,285.19828596704394,-4.277709000829532,280.2974289505659"></path>
    <path class="index-8" d="M13.398449472891217,192.59748514523653C14.877679730798784,188.46331352698203,16.356909988706352,184.32914190872756,18.145481821733433,180.04422348807762C19.934053654760515,175.7593050674277,22.031967062907103,171.3236398443823,24.1298804710537,166.8879746213369C26.22779387920029,162.4523093982915,28.325707287346884,158.0166441752461,30.635955292565416,153.69447415888328C32.94620329778396,149.37230414252048,35.46878590007444,145.16362933284026,37.99136850236492,140.95495452316004C40.513951104655405,136.74627971347982,43.036533706945896,132.53760490379963,45.759303981586335,128.46269122035844C48.48207425622679,124.38777753691726,51.40503220321721,120.44662497971508,54.32799015020763,116.50547242251292C57.25094809719804,112.56431986531076,60.17390604418846,108.62316730810859,63.28297682208839,104.83475360393494C66.39204759998835,101.04633989976132,69.68723120879783,97.4106650486162,72.9824148176073,93.77499019747108C76.27759842641677,90.13931534632597,79.57278203522625,86.50364049518085,83.03821126520354,83.03821126520357C86.50364049518083,79.57278203522627,90.13931534632593,76.27759842641682,93.77499019747101,72.98241481760736C97.41066504861608,69.6872312087979,101.04633989976118,66.39204759998844,104.87060747121649,63.25638578183308C108.69487504267181,60.12072396367771,112.70773533443736,57.14458393617644,116.64888789163956,54.221625989186016C120.59004044884172,51.298668042195594,124.45948527148055,48.428892175716015,128.49854508764005,45.73271294133099C132.53760490379955,43.03653370694597,136.74627971347977,40.51395110465548,140.95495452315996,37.991368502365006C145.16362933284015,35.46878590007452,149.37230414252033,32.946203297784045,153.2615599680104,30.840708455831813C157.15081579350047,28.73521361387957,160.72065263480036,27.04680653226558,164.29048947610028,25.358399450651593C167.8603263174002,23.6699923690376,171.43016315870008,21.981585287423613,173.21508157935003,28.83349932137455C175,35.68541335532549,175,51.077648504841356,175,66.46988365435722C175,81.86211880387309,175,97.25435395338894,175,112.6465891029048C175,128.03882425242068,175,143.43105940193655,175,158.82329455145242C175,174.2155297009683,175,189.60776485048413,168.08169827913204,197.30388242524205C161.16339655826405,205,147.32679311652808,205,133.49018967479213,205C119.65358623305617,205,105.8169827913202,205,91.98037934958425,205C78.1437759078483,205,64.30717246611233,205,50.47056902437638,205C36.63396558264042,205,22.797362140904468,205,16.618675548990275,202.93291419087276C10.43998895707608,200.8658283817455,11.919219214983649,196.73165676349103,13.398449472891217,192.59748514523653"></path>
</svg>
```


## Organization by hospital regions

Here is the current list of hospital regions in Helse Sør-Øst.

```html
<select class="form-select form-select-sm" id="project-organization" name="organization" required="">
  <option value=""></option>
  <option value="OUS">Oslo University Hospital, Rikshospitalet, Ullevål, Radiumhospitalet, Aker</option>
  <option value="Ahus">Akershus University Hospital, Nordbyhagen (Lørenskog), Kongsvinger</option>
  <option value="SØ">Sykehuset Østfold, Kalnes (Sarpsborg), Moss</option>
  <option value="SiV">Sykehuset i Vestfold, Tønsberg, Larvik</option>
  <option value="ST">Sykehuset Telemark, Skien, Notodden, Porsgrunn, Rjukan</option>
  <option value="SSHF">Sørlandet Sykehus, Kristiansand, Arendal, Flekkefjord</option>
  <option value="SI">Sykehuset Innlandet, Hamar, Elverum, Lillehammer, Gjøvik, Kongsvinger (psychiatry)</option>
  <option value="VVHF">Vestre Viken, Drammen, Bærum, Ringerike (Hønefoss), Kongsberg</option>
  <option value="SUN">Sunnaas Sykehus, Nesodden (Specialized rehabilitation hospital)</option>
  <option value="NAT EU">NAT EU</option>
  <option value="OTHER">Other</option>
</select>
```

Each of the hospital regions can have hundreds of projects. A user that uses Clara might predominantly be interested in his/her own regions projects. Introduce a preferred region for each user (can be changed on the users account profile page). The initial value of the preferred region should come from PingFederates roles. The admin user should be able to edit this assignment as new roles are coming in from PingFederate (map PingFederate information to preferred region list). The project overview pages should be sorted (preferred region first). Ensure that "last used today" is specific for the current user and not system wide.

If an administrator assigns a user to a project that administrators preferred region can serve as the first placeholder for the users preferred region.

**Status:** Narrowed 2026-11-03 — the select quoted above listed every Helse Sør-Øst hospital; it now offers the four institutions in use — `OUS`, `Ahus` (Akershus), `SiV` (Sykehuset i Vestfold) and `SSHF` (Sørlandet) — followed by `NAT EU` and Other. `SØ`, `ST`, `SI`, `VVHF` and `SUN` are withdrawn, from the project form and from the region list this one enumeration also drives: a stored value keeps its code, is shown as the bare code rather than a hospital name, and groups after every listed region (REQ-DB-006, REQ-UI-012, `User_Interface_Design.md` §5.2). Tests: `tests/php/m3_admin_test.php`, `tests/php/regions_test.php`, `e2e/tests/regions.spec.ts`.

## Record display

If a record instrument is displayed the top shows a dropdown for selecting another event and a list of instrument buttons (for the current event). Rearrange both the dropdown and the list of buttons into a table where the rows are the instruments and the columns are the events (in order). Each cell in the table should display the completeness marker from the record status dashboard with the same color scheme. Selecting one of the completness markers should load that instrument (for the current record).


## Sign in to FIONA with CLARA

The AC.php in FIONA is the current way to log in to FIONA. Another way to authenticate is in CLARA (using the golang server). To simplify the setup I would like to have a backward compatible way of using CLARA login and authentication from FIONA — if CLARA exists. If there is no CLARA the current AC.php should continue to work. The roles stay in FIONA.

An LDAP login to CLARA should succeed even when no account exists yet. As no project is linked to the new account, the project list for that user is empty. The user waits for an administrator to add the account to a project before the user can work.

OAuth2 sign-ins work the same way (2026-11-02: "just switch OAuth2 to open mode, same as LDAP(s)"). So that administrators can find these accounts, the user list in the Control Panel can be searched by address or name, filtered by sign-in source and "in no project", shows when each account was created, and is paged. On a project's member page the administrator types the account's address instead of picking it from a list of every account.

**Status:** CLARA side done 2026-11-02. CLARA signs registered applications in with an authorization code and PKCE (Sequence K, REQ-AUTH-092…096, `Design/Authentication_Authorization_Design.md` §2.13). The application gets the user's id, address and name, and a grant it checks every few minutes; signing out of CLARA, disabling the account or ending its sessions ends the grant. Applications are registered as `SSO_CLIENT_n_*` (REQ-CFG-038, INSTALL.md §14.2). A first LDAP or OAuth2 sign-in now creates the account — not an administrator, in no project — instead of refusing it (REQ-AUTH-091, DEV-AUTH-21; OAuth2 added the same day at the owner's request). Because that can create many accounts, Control Panel → Users now searches, filters (source, in no project) and pages on the server, and the Members page takes a typed address with suggestions instead of a list of every account (REQ-API-186, REQ-UI-011/013). FIONA's side (AC.php and its login page) is not changed yet.


What about preventing click-jacking? It would be an option to prevent external websites from embedding Clara into their websites.

Is Fiona or Clara using any of these functions in php or can they be listed without any issue as "disable_functions": exec,passthru,proc_open,popen,shell_exec ?
